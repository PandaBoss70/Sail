package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// A job-level durable intent must exist before calling this helper. Changing
// only the manifest can otherwise strand the App at a mismatched destination.
// No bytes move here. Existing stages/publications need explicit abandonment.
func retargetPersistentDynamicPlan(manifest, oldFinal, newFinal string) (result error) {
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
	if value.Publication != nil || value.Assembly != nil {
		return errors.New("Abandon the pending publication binding before changing its destination")
	}
	if value.Recovery != nil {
		return errors.New("Finish recovery before changing the final destination")
	}
	if e = validateDynamicOutputPaths(filepath.Dir(manifest), value.Directory, newFinal); e != nil {
		return e
	}
	if value.PlannedFinal != "" && value.PlannedFinal != oldFinal && value.PlannedFinal != newFinal {
		return errors.New("Dynamic destination changed outside this retarget operation")
	}
	if _, e = os.Lstat(newFinal); e == nil {
		return errors.New("New dynamic destination already exists; no files were changed")
	} else if !os.IsNotExist(e) {
		return e
	}
	if value.PlannedFinal == newFinal {
		return nil
	}
	value.PlannedFinal = newFinal
	return saveDynamicWorkspaceManifest(manifest, value)
}

// App intent persists before the manifest switch. Retrying is idempotent even
// after a crash between stores. A failed switch retains the requested intent
// for explicit retry/cancel, never silently resumes at the old destination.
func (a *App) retargetDynamicJob(j *Job, newFinal string) error {
	a.mu.Lock()
	binding := *j.Dynamic
	if binding.PendingFinal != "" && binding.PendingFinal != newFinal {
		a.mu.Unlock()
		return errors.New("Finish or cancel the pending destination change before choosing another")
	}
	for _, other := range a.state.Jobs {
		if other.ID != j.ID && a.jobReservesDestination(other, newFinal) {
			a.mu.Unlock()
			return errors.New("Destination is reserved by another download")
		}
	}
	if e := validateDynamicOutputPaths(filepath.Dir(binding.Manifest), binding.Directory, newFinal); e != nil {
		a.mu.Unlock()
		return e
	}
	if binding.PendingFinal == "" {
		// Before recording intent, reject obvious collisions and an existing
		// publication/recovery. The locked helper repeats validation at commit.
		value, e := readDynamicWorkspaceManifest(binding.Manifest)
		if os.IsNotExist(e) {
			if _, collision := os.Lstat(newFinal); !os.IsNotExist(collision) {
				a.mu.Unlock()
				if collision != nil {
					return collision
				}
				return errors.New("New dynamic destination already exists; no files were changed")
			}
			before := *j.Dynamic
			name, folder := j.Name, j.Folder
			j.Dynamic.Final = newFinal
			j.Name = filepath.Base(newFinal)
			j.Folder = filepath.Dir(newFinal)
			e = a.save()
			if e != nil {
				*j.Dynamic = before
				j.Name = name
				j.Folder = folder
			}
			a.mu.Unlock()
			return e
		}
		if e != nil {
			a.mu.Unlock()
			return e
		}
		if value.Publication != nil || value.Assembly != nil || value.Recovery != nil {
			a.mu.Unlock()
			return errors.New("Finish recovery or abandon pending publication before changing destination")
		}
		if _, e = os.Lstat(newFinal); e == nil {
			a.mu.Unlock()
			return errors.New("New dynamic destination already exists; no files were changed")
		} else if !os.IsNotExist(e) {
			a.mu.Unlock()
			return e
		}
		j.Dynamic.PendingFinal = newFinal
		if e = a.save(); e != nil {
			j.Dynamic.PendingFinal = ""
			a.mu.Unlock()
			return e
		}
	}
	a.mu.Unlock()
	if e := retargetPersistentDynamicPlan(binding.Manifest, binding.Final, newFinal); e != nil {
		return e
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	before := *j.Dynamic
	name, folder := j.Name, j.Folder
	j.Dynamic.Final = newFinal
	j.Dynamic.PendingFinal = ""
	j.Name = filepath.Base(newFinal)
	j.Folder = filepath.Dir(newFinal)
	if e := a.save(); e != nil {
		*j.Dynamic = before
		j.Name = name
		j.Folder = folder
		return e
	}
	return nil
}

func (a *App) cancelDynamicRetarget(j *Job) (result error) {
	a.mu.Lock()
	binding := *j.Dynamic
	a.mu.Unlock()
	if binding.PendingFinal == "" {
		return nil
	}
	release, e := ownDynamicWorkspace(filepath.Dir(binding.Manifest))
	if e != nil {
		return e
	}
	defer func() {
		if e := release(); e != nil && result == nil {
			result = e
		}
	}()
	value, e := readDynamicWorkspaceManifest(binding.Manifest)
	if e != nil {
		return e
	}
	if value.PlannedFinal != binding.Final && !(value.PlannedFinal == "" && value.Publication == nil && value.Assembly == nil) {
		return errors.New("Destination change already committed; retry it to update the job")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	j.Dynamic.PendingFinal = ""
	if e = a.save(); e != nil {
		j.Dynamic.PendingFinal = binding.PendingFinal
		return e
	}
	return nil
}

// Caller holds App.mu. A pending destination is reserved alongside the old
// one until the durable two-store transition finishes or is safely canceled.
func (a *App) jobReservedDestinations(j *Job) []string {
	if j.Status == "canceled" {
		return nil
	}
	paths := []string{filepath.Join(a.jobFolder(j), j.Name)}
	if j.Dynamic != nil && j.Dynamic.PendingFinal != "" {
		paths = append(paths, j.Dynamic.PendingFinal)
	}
	return paths
}
func (a *App) jobReservesDestination(j *Job, dest string) bool {
	for _, path := range a.jobReservedDestinations(j) {
		if strings.EqualFold(path, dest) {
			return true
		}
	}
	return false
}
