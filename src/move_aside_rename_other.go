//go:build !linux && !windows && !darwin

package main

import (
	"errors"
	"os"
)

// No handle-relative no-replace rename is available here, so moving a file aside is refused on this platform.
func renameNoReplaceIn(root *os.Root, folder, old, new string) error {
	return errors.ErrUnsupported
}
