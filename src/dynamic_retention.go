package main

import (
	"errors"
	"path/filepath"
)

type dynamicRetainedReference struct{ Kind, Path, Staged string }

func listDynamicRetainedReferences(manifest string) (refs []dynamicRetainedReference, result error) {
	refs = []dynamicRetainedReference{}
	release, e := ownDynamicWorkspace(filepath.Dir(manifest))
	if e != nil {
		return nil, e
	}
	defer func() {
		if e := release(); e != nil && result == nil {
			result = e
		}
	}()
	value, e := readDynamicWorkspaceManifest(manifest)
	if e != nil {
		return nil, e
	}
	for _, path := range value.RetainedRecoveryDirectories {
		refs = append(refs, dynamicRetainedReference{Kind: "retained-recovery", Path: path})
	}
	for _, record := range value.RetainedPublications {
		refs = append(refs, dynamicRetainedReference{Kind: "retained-publication", Path: record.Final, Staged: record.Staged})
	}
	return refs, nil
}

// Explicitly forget a historical reference only. It neither verifies ownership
// of its bytes nor deletes anything. Current/pending paths remain in manifest.
func forgetDynamicRetainedReference(manifest, kind, path string) (result error) {
	release, e := ownDynamicWorkspace(filepath.Dir(manifest))
	if e != nil {
		return e
	}
	defer func() {
		if e := release(); e != nil && result == nil {
			result = e
		}
	}()
	value, e := readDynamicWorkspaceManifest(manifest)
	if e != nil {
		return e
	}
	if path == "" || !filepath.IsAbs(path) {
		return errors.New("Confirm the exact retained path before forgetting its reference")
	}
	found := false
	count := 0
	switch kind {
	case "retained-recovery":
		kept := []string{}
		for _, old := range value.RetainedRecoveryDirectories {
			if old == path {
				found = true
				count++
			} else {
				kept = append(kept, old)
			}
		}
		value.RetainedRecoveryDirectories = kept
	case "retained-publication":
		kept := []dynamicRetainedPublication{}
		for _, old := range value.RetainedPublications {
			if old.Final == path {
				found = true
				count++
			} else {
				kept = append(kept, old)
			}
		}
		value.RetainedPublications = kept
	default:
		return errors.New("Unknown retained reference kind")
	}
	if count > 1 {
		return errors.New("Retained reference changed; inspect the list again")
	}
	if !found {
		return errors.New("Retained reference changed; inspect the list again")
	}
	return saveDynamicWorkspaceManifest(manifest, value)
}
