//go:build darwin

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// renameNoReplaceIn renames old to new inside the open folder with renameatx_np(RENAME_EXCL): one atomic step that fails
// with EEXIST if new exists and never deletes or overwrites anything. It works relative to the folder handle, not the
// folder path.
func renameNoReplaceIn(root *os.Root, folder, old, new string) error {
	dir, e := root.Open(".")
	if e != nil {
		return e
	}
	defer dir.Close()
	fd := int(dir.Fd())
	return unix.RenameatxNp(fd, old, fd, new, unix.RENAME_EXCL)
}
