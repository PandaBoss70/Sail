package main

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
)

func dynamicPathsOverlap(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" {
		a = strings.ToLower(a)
		b = strings.ToLower(b)
	}
	relative, e := filepath.Rel(a, b)
	if e == nil && (relative == "." || relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))) {
		return true
	}
	relative, e = filepath.Rel(b, a)
	return e == nil && (relative == "." || relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}
func validateDynamicPathSeparation(control, source, parent string) error {
	for _, path := range []string{control, source, parent} {
		if e := validateDynamicPlainPath(path); e != nil {
			return e
		}
	}
	if !filepath.IsAbs(control) || !filepath.IsAbs(source) || !filepath.IsAbs(parent) || dynamicPathsOverlap(control, source) || dynamicPathsOverlap(source, parent) || dynamicPathsOverlap(control, parent) {
		return errors.New("Keep dynamic control, data, and recovery folders separate")
	}
	return nil
}

// The persistent runner and recovery manager share the control lock. Recovery
// intent blocks all network work until the explicit recovery switch commits.
func runPersistentDynamicSession(ctx context.Context, manifestPath string, c confirmedDynamicConfig) (final DynamicSealedLayout, result error) {
	release, e := ownDynamicWorkspace(filepath.Dir(manifestPath))
	if e != nil {
		return final, e
	}
	defer func() {
		if e := release(); e != nil && result == nil {
			result = e
		}
	}()
	value, e := readDynamicWorkspaceManifest(manifestPath)
	if e != nil {
		return final, e
	}
	if dynamicPathsOverlap(filepath.Dir(manifestPath), value.Directory) {
		return final, errors.New("Keep dynamic control and data folders separate")
	}
	if value.Publication != nil || value.Assembly != nil {
		return value.Checkpoint, errors.New("Dynamic publication is pending or complete; network work refused")
	}
	if value.Recovery != nil {
		return value.Checkpoint, errors.New("Dynamic recovery is pending. Finish or retarget it before downloading")
	}
	if value.PlannedFinal != "" {
		if c.PlannedFinal != "" && filepath.Clean(c.PlannedFinal) != filepath.Clean(value.PlannedFinal) {
			return value.Checkpoint, errors.New("Planned final destination changed; confirm a separate retarget before continuing")
		}
		c.PlannedFinal = value.PlannedFinal
	}
	if c.PlannedFinal != "" && dynamicPathsOverlap(filepath.Dir(manifestPath), c.PlannedFinal) {
		return value.Checkpoint, errors.New("Keep planned final destination outside control folder")
	}
	if value.PlannedFinal == "" && c.PlannedFinal != "" {
		candidate := value
		candidate.PlannedFinal = c.PlannedFinal
		if e = saveDynamicWorkspaceManifest(manifestPath, candidate); e != nil {
			return value.Checkpoint, e
		}
		value = candidate
	}
	c.Directory = value.Directory
	c.Checkpoint = value.Checkpoint
	c.Commit = func(next DynamicSealedLayout) error {
		candidate := value
		candidate.Checkpoint = next
		if e := saveDynamicWorkspaceManifest(manifestPath, candidate); e != nil {
			return e
		}
		value = candidate
		if c.Observe != nil {
			c.Observe(cloneDynamicCheckpoint(next))
		}
		return nil
	}
	return runProbedConfirmedDynamic(ctx, c)
}
