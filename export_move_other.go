//go:build !windows

package main

import "os"

// moveNoReplace publishes src as dst without ever replacing dst: a hard link fails if dst exists, and only then is the staged
// name removed. (A plain rename would silently replace a file created in the meantime.)
func moveNoReplace(src, dst string) error {
	if e := os.Link(src, dst); e != nil {
		return e
	}
	// dst now exists and is ours; a stage name that cannot be removed is cleaned up with the stage folder, so this is not a failure.
	os.Remove(src)
	return nil
}
