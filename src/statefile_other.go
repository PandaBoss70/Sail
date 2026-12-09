//go:build !windows

package main

import "os"

// replaceStateFile puts the freshly written temporary file in place of the real one. A rename inside one folder is
// atomic on every platform Sail runs on.
func replaceStateFile(from, to string) error { return os.Rename(from, to) }

// syncStateFolder flushes the folder entry itself, so the rename survives a power cut and not only the file contents.
// It is best effort: a folder that cannot be opened or flushed is not a reason to fail the save.
func syncStateFolder(dir string) {
	d, e := os.Open(dir)
	if e != nil {
		return
	}
	d.Sync()
	d.Close()
}
