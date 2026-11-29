package main

import (
	"os"
	"path/filepath"
)

// Where Sail keeps its own data (settings, download list, tools). Precedence:
//  1. SAIL_DATA_DIR (explicit; used by tests and scripted setups).
//  2. A portable copy: a regular file named sail-portable.txt next to the
//     program. Data then lives in "SailData\<edition>" beside the program (the folder name is "guest", kept so existing data stays
//     in place), nothing is written to the user profile, and Windows startup is never changed.
//  3. The installed layout: <user config dir>/SailDownloads/<edition>.
//
// A symlink or directory with the marker's name does not make a copy portable.
func sailDataDir(exeDir string) (string, error) {
	if d := os.Getenv("SAIL_DATA_DIR"); d != "" {
		return d, nil
	}
	if portableCopy(exeDir) {
		per := filepath.Join(exeDir, "SailData", edition)
		return per, nil
	}
	base, e := os.UserConfigDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(base, "SailDownloads", edition), nil
}

func portableCopy(exeDir string) bool {
	fi, e := os.Lstat(filepath.Join(exeDir, portableMarker))
	return e == nil && fi.Mode().IsRegular()
}
