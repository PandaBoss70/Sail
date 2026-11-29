package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A video or stream download is saved straight into the folder the user chose. While it runs, its working files live
// in a work folder of its own (inside the temporary folder when one is set, else in Sail's own data folder), so the
// chosen folder never gets an extra subfolder. The work folder name is fixed per download, so an interrupted
// download continues from the same place.
func (a *App) videoWorkFolder(j *Job) string {
	if j.TempFolder != "" {
		return filepath.Join(j.TempFolder, "Video-"+j.ID)
	}
	return filepath.Join(a.dir, "video-work", j.ID)
}

// freeFileName returns base, or "name (2).ext" and so on, so a finished video never replaces a file that is there.
func freeFileName(dir, base string) string {
	if _, e := os.Lstat(filepath.Join(dir, base)); os.IsNotExist(e) {
		return base
	}
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for n := 2; n < 10000; n++ {
		c := fmt.Sprintf("%s (%d)%s", stem, n, ext)
		if _, e := os.Lstat(filepath.Join(dir, c)); os.IsNotExist(e) {
			return c
		}
	}
	return base
}
