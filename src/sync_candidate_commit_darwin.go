//go:build darwin

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// commitSyncCandidateCopy renames source to target inside the open folder with renameatx_np(RENAME_EXCL), which never
// replaces an existing target.
func commitSyncCandidateCopy(root *os.Root, source, target string) error {
	directory, e := root.Open(".")
	if e != nil {
		return e
	}
	defer directory.Close()
	fd := int(directory.Fd())
	return unix.RenameatxNp(fd, source, fd, target, unix.RENAME_EXCL)
}
func supportsSyncCandidateCopy() bool { return true }
