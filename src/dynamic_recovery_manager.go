package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// Production-recovery candidate, still isolated. The control directory must be
// private to one download. Its lock covers manifest intent, copy and switch.
func recoverDynamicWorkspace(ctx context.Context, manifestPath, recoveryParent string) (value dynamicWorkspaceManifest, result error) {
	release, e := ownDynamicWorkspace(filepath.Dir(manifestPath))
	if e != nil {
		return value, e
	}
	defer func() {
		if e := release(); e != nil && result == nil {
			result = e
		}
	}()
	value, e = readDynamicWorkspaceManifest(manifestPath)
	if e != nil {
		return value, e
	}
	if value.Publication != nil || value.Assembly != nil {
		return value, errors.New("Dynamic publication exists; recovery refused")
	}
	if dynamicPathsOverlap(filepath.Dir(manifestPath), value.Directory) {
		return value, errors.New("Keep dynamic control and data folders separate")
	}
	sourceRelease, e := ownDynamicWorkspace(value.Directory)
	if e != nil {
		return value, e
	}
	defer func() {
		if e := sourceRelease(); e != nil && result == nil {
			result = e
		}
	}()
	if value.Recovery == nil {
		if e = verifyDynamicSeals(ctx, value.Directory, value.Checkpoint); e == nil {
			return value, nil
		}
		if e = validateDynamicPathSeparation(filepath.Dir(manifestPath), value.Directory, recoveryParent); e != nil {
			return value, e
		}
		// Reserve a random destination name, persist intent before any data copying.
		destination := filepath.Join(recoveryParent, "sail-recovered-"+randomID(12))
		if _, e = os.Lstat(destination); !os.IsNotExist(e) {
			if e == nil {
				e = errors.New("Recovery destination already exists")
			}
			return value, e
		}
		value.Recovery = &dynamicRecoveryIntent{Source: value.Directory, Destination: destination}
		if e = saveDynamicWorkspaceManifest(manifestPath, value); e != nil {
			return value, e
		}
	}
	if len(value.RetainedRecoveryDirectories) >= 64 {
		return value, errors.New("Review retained recovery folders before completing recovery")
	}
	intent := *value.Recovery
	if dynamicPathsOverlap(intent.Source, intent.Destination) || dynamicPathsOverlap(filepath.Dir(manifestPath), intent.Destination) {
		return value, errors.New("Keep dynamic recovery destination separate from control and source folders")
	}
	// Refuse concurrent scheduler or recovery access to either workspace. Stale
	// locks remain explicit blockers after abrupt process death.
	destinationRelease, e := ownDynamicWorkspace(intent.Destination)
	if e != nil {
		return value, e
	}
	defer func() {
		if e := destinationRelease(); e != nil && result == nil {
			result = e
		}
	}()
	if e = copyDynamicConfirmedPrefixes(ctx, intent.Source, intent.Destination, value.Checkpoint); e != nil {
		return value, e
	}
	next := value
	next.RetainedRecoveryDirectories = append(append([]string(nil), value.RetainedRecoveryDirectories...), intent.Source)
	next.Directory = intent.Destination
	next.Recovery = nil
	if e = saveDynamicWorkspaceManifest(manifestPath, next); e != nil {
		return value, e
	}
	return next, nil
}

// Explicit retarget preserves the failed destination and records it as retained
// evidence. It never clears recovery in order to resume an unconfirmed source.
func retargetDynamicRecovery(manifestPath, newParent string) (value dynamicWorkspaceManifest, result error) {
	release, e := ownDynamicWorkspace(filepath.Dir(manifestPath))
	if e != nil {
		return value, e
	}
	defer func() {
		if e := release(); e != nil && result == nil {
			result = e
		}
	}()
	value, e = readDynamicWorkspaceManifest(manifestPath)
	if e != nil {
		return value, e
	}
	if value.Recovery == nil {
		return value, errors.New("No dynamic recovery is pending")
	}
	if e = validateDynamicPathSeparation(filepath.Dir(manifestPath), value.Directory, newParent); e != nil {
		return value, e
	}
	sourceRelease, e := ownDynamicWorkspace(value.Directory)
	if e != nil {
		return value, e
	}
	defer func() {
		if e := sourceRelease(); e != nil && result == nil {
			result = e
		}
	}()
	for _, old := range append(append([]string(nil), value.RetainedRecoveryDirectories...), value.Recovery.Destination) {
		if dynamicPathsOverlap(old, newParent) {
			return value, errors.New("Choose a recovery parent separate from retained recovery folders")
		}
	}
	destination := filepath.Join(newParent, "sail-recovered-"+randomID(12))
	if _, e = os.Lstat(destination); !os.IsNotExist(e) {
		if e == nil {
			e = errors.New("Recovery destination already exists")
		}
		return value, e
	}
	next := value
	next.RetainedRecoveryDirectories = append(append([]string(nil), value.RetainedRecoveryDirectories...), value.Recovery.Destination)
	if len(next.RetainedRecoveryDirectories) > 64 {
		return value, errors.New("Too many retained recovery folders. Review them before retargeting again")
	}
	next.Recovery = &dynamicRecoveryIntent{Source: value.Directory, Destination: destination}
	if e = saveDynamicWorkspaceManifest(manifestPath, next); e != nil {
		return value, e
	}
	return next, nil
}
