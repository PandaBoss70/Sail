//go:build linux

package main

import (
	"golang.org/x/sys/unix"
	"os"
)

func commitSyncCandidateCopy(root *os.Root, source, target string) error {
	directory, e := root.Open(".")
	if e != nil {
		return e
	}
	defer directory.Close()
	return unix.Renameat2(int(directory.Fd()), source, int(directory.Fd()), target, unix.RENAME_NOREPLACE)
}
func supportsSyncCandidateCopy() bool { return true }
