package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Experimental persistent workspace binding. All writes replace one full
// manifest only after its temporary file is synced. Callers own the job lock.
type dynamicWorkspaceManifest struct {
	RetainedRecoveryDirectories []string
	Version                     int
	PlannedFinal                string `json:",omitempty"`
	Directory                   string
	Checkpoint                  DynamicSealedLayout
	RetainedPublications        []dynamicRetainedPublication `json:",omitempty"`
	Assembly                    *dynamicAssemblyIntent       `json:",omitempty"`
	Publication                 *dynamicPublication          `json:",omitempty"`
	Recovery                    *dynamicRecoveryIntent       `json:",omitempty"`
}
type dynamicRecoveryIntent struct{ Source, Destination string }

func validateDynamicWorkspaceManifest(value dynamicWorkspaceManifest) error {
	if value.PlannedFinal != "" {
		if e := validateDynamicPlainPath(value.PlannedFinal); e != nil {
			return e
		}
		if dynamicPathsOverlap(value.Directory, value.PlannedFinal) {
			return errors.New("Planned final overlaps data workspace")
		}
	}
	if value.Version != 1 || !filepath.IsAbs(value.Directory) {
		return errors.New("Invalid dynamic workspace manifest")
	}
	if _, e := newDynamicCoordinator(value.Checkpoint, func(DynamicSealedLayout) error { return nil }); e != nil {
		return e
	}
	if len(value.RetainedRecoveryDirectories) > 64 {
		return errors.New("Invalid retained dynamic recovery folders")
	}
	for _, path := range value.RetainedRecoveryDirectories {
		if !filepath.IsAbs(path) {
			return errors.New("Invalid retained dynamic recovery folder")
		}
	}
	if len(value.RetainedPublications) > 64 {
		return errors.New("Too many retained dynamic publications")
	}
	for _, p := range value.RetainedPublications {
		if !filepath.IsAbs(p.Staged) || !filepath.IsAbs(p.Final) {
			return errors.New("Invalid retained publication")
		}
	}
	if a := value.Assembly; a != nil {
		if value.Publication != nil || value.Recovery != nil || !filepath.IsAbs(a.Staged) || !filepath.IsAbs(a.Final) || filepath.Clean(a.Staged) == filepath.Clean(a.Final) || filepath.Dir(a.Staged) != filepath.Dir(a.Final) || !strings.HasPrefix(filepath.Base(a.Staged), ".sail-dynamic-publishing-") || dynamicPathsOverlap(value.Directory, a.Final) {
			return errors.New("Invalid dynamic assembly intent")
		}
	}
	if value.PlannedFinal != "" {
		if value.Publication != nil && filepath.Clean(value.Publication.Final) != filepath.Clean(value.PlannedFinal) || value.Assembly != nil && filepath.Clean(value.Assembly.Final) != filepath.Clean(value.PlannedFinal) {
			return errors.New("Publication differs from planned destination")
		}
	}
	if p := value.Publication; p != nil {
		if !strings.HasPrefix(filepath.Base(p.Staged), ".sail-dynamic-publishing-") {
			return errors.New("Invalid dynamic staging filename")
		}

		digest, e := hex.DecodeString(p.SHA256)
		if e != nil || len(digest) != 32 || p.Size != value.Checkpoint.Layout.Total || !filepath.IsAbs(p.Staged) || !filepath.IsAbs(p.Final) || filepath.Clean(p.Staged) == filepath.Clean(p.Final) || filepath.Dir(p.Staged) != filepath.Dir(p.Final) || dynamicPathsOverlap(value.Directory, p.Final) || value.Recovery != nil {
			return errors.New("Invalid dynamic publication receipt")
		}
		for i, span := range value.Checkpoint.Layout.Spans {
			if value.Checkpoint.Parts[i].Size != span.End-span.Start+1 {
				return errors.New("Incomplete dynamic publication checkpoint")
			}
		}
	}
	if value.Recovery != nil {
		if value.Recovery.Source != value.Directory || !filepath.IsAbs(value.Recovery.Destination) || filepath.Clean(value.Recovery.Source) == filepath.Clean(value.Recovery.Destination) {
			return errors.New("Invalid dynamic recovery intent")
		}
	}
	return nil
}
func readDynamicWorkspaceManifest(path string) (dynamicWorkspaceManifest, error) {
	var value dynamicWorkspaceManifest
	if e := validateDynamicPlainPath(path); e != nil {
		return value, e
	}
	f, e := os.Open(path)
	if e != nil {
		return value, e
	}
	defer f.Close()
	stat, e := f.Stat()
	if e != nil {
		return value, e
	}
	if !stat.Mode().IsRegular() || stat.Size() > 4*1024*1024 {
		return value, errors.New("Invalid dynamic manifest file")
	}
	decoder := json.NewDecoder(f)
	decoder.DisallowUnknownFields()
	if e = decoder.Decode(&value); e != nil {
		return value, e
	}
	var extra interface{}
	if e = decoder.Decode(&extra); e != io.EOF {
		return value, errors.New("Trailing dynamic manifest content")
	}
	if a := value.Assembly; a != nil && dynamicPathsOverlap(filepath.Dir(path), a.Final) {
		return value, errors.New("Dynamic assembly overlaps control folder")
	}
	if p := value.Publication; p != nil && dynamicPathsOverlap(filepath.Dir(path), p.Final) {
		return value, errors.New("Dynamic publication overlaps control folder")
	}
	return value, validateDynamicWorkspaceManifest(value)
}
func saveDynamicWorkspaceManifest(path string, value dynamicWorkspaceManifest) error {
	if a := value.Assembly; a != nil && dynamicPathsOverlap(filepath.Dir(path), a.Final) {
		return errors.New("Dynamic assembly overlaps control folder")
	}

	if p := value.Publication; p != nil && dynamicPathsOverlap(filepath.Dir(path), p.Final) {
		return errors.New("Dynamic publication overlaps control folder")
	}

	if e := validateDynamicPlainPath(path); e != nil {
		return e
	}
	if e := validateDynamicWorkspaceManifest(value); e != nil {
		return e
	}
	data, e := json.MarshalIndent(value, "", "  ")
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	temp, e := os.CreateTemp(filepath.Dir(path), ".sail-manifest-")
	if e != nil {
		return e
	}
	name := temp.Name()
	defer os.Remove(name)
	if e = temp.Chmod(0600); e == nil {
		_, e = temp.Write(data)
	}
	if e == nil {
		e = temp.Sync()
	}
	closeError := temp.Close()
	if e == nil {
		e = closeError
	}
	if e != nil {
		return e
	}
	if e = replaceLicenseFile(name, path); e != nil {
		return e
	}
	return syncDynamicDirectory(filepath.Dir(path))
}
