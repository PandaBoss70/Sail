//go:build windows

package main

import (
	"os"
	"path/filepath"
)

// Windows: MoveFileEx without the replace flag fails if the new name exists and never deletes anything. It takes paths, so a
// folder swapped after the checks is not covered here. Not verified on native Windows.
func renameNoReplaceIn(root *os.Root, folder, old, new string) error {
	return moveNoReplace(filepath.Join(folder, old), filepath.Join(folder, new))
}
