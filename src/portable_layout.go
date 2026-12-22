package main

import (
	"os"
	"path/filepath"
)

// Where Sail keeps its own data (settings, download list, tool receipts). Sail is always portable:
//  1. SAIL_DATA_DIR (explicit; used by tests and scripted setups).
//  2. Otherwise the "SailData" folder next to the program. Nothing is written to the user profile.
//
// Earlier builds kept the data one level deeper, in "SailData\guest". The first start of this layout moves that
// content up into "SailData" (see migrateSailData) and never overwrites data that is already there.
func sailDataDir(exeDir string) (string, error) {
	if d := os.Getenv("SAIL_DATA_DIR"); d != "" {
		return d, nil
	}
	dir := filepath.Join(exeDir, "SailData")
	migrateSailData(dir)
	adoptInstalledData(dir, installedDataCandidates())
	return dir, nil
}

// portableCopy: Sail is always a portable copy now.
func portableCopy(exeDir string) bool { return true }

// migrateSailData moves the content of dir\guest up into dir, once. It does nothing when dir already holds
// state.json (current data wins) or when there is no old folder. Entries are renamed inside the same folder, so
// nothing is copied and nothing is overwritten. It returns the number of entries moved.
func migrateSailData(dir string) int {
	old := filepath.Join(dir, "guest")
	if fi, e := os.Lstat(old); e != nil || !fi.IsDir() {
		return 0
	}
	if _, e := os.Lstat(filepath.Join(dir, "state.json")); e == nil {
		return 0
	}
	entries, e := os.ReadDir(old)
	if e != nil {
		return 0
	}
	moved := 0
	for _, en := range entries {
		to := filepath.Join(dir, en.Name())
		if _, e := os.Lstat(to); e == nil {
			continue
		}
		if os.Rename(filepath.Join(old, en.Name()), to) == nil {
			moved++
		}
	}
	os.Remove(old) // only succeeds when empty
	return moved
}
