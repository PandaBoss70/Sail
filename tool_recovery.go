package main

import (
	"errors"
	"os"
	"path/filepath"
)

// Explicit user action only. No package or bundled executable is deleted.
// Damaged active metadata is retained for diagnosis, never silently ignored.
func (a *App) resetManagedToolsToBundled() error {
	a.toolRegistryMu.Lock()
	defer a.toolRegistryMu.Unlock()
	if a.toolRegistry != nil {
		return a.toolRegistry.switchSelection(ManagedToolSelection{})
	}
	root := filepath.Join(a.dir, "managed-tools")
	if _, e := os.Lstat(root); e == nil {
		if e = rejectToolReparse(root); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if e := os.MkdirAll(root, 0700); e != nil {
		return e
	}
	path := filepath.Join(root, "active.json")
	backup := ""
	if st, e := os.Lstat(path); e == nil {
		if e = rejectToolReparse(path); e != nil {
			return e
		}
		if !st.Mode().IsRegular() {
			return errors.New("Invalid managed tools metadata")
		}
		f, e := os.CreateTemp(root, "quarantined-active-*.json")
		if e != nil {
			return e
		}
		backup = f.Name()
		f.Close()
		if e = os.Remove(backup); e != nil {
			return e
		}
		if e = os.Rename(path, backup); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	r := &ToolRegistry{root: root, selected: ManagedToolSelection{}}
	if e := r.switchSelection(ManagedToolSelection{}); e != nil {
		if backup != "" {
			if re := os.Rename(backup, path); re != nil {
				return errors.New("Bundled reset failed; previous metadata remains quarantined")
			}
		}
		return e
	}
	a.toolRegistry = r
	return nil
}
