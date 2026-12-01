//go:build darwin

package main

import "golang.org/x/sys/unix"

// moveDynamicNoReplace renames source to target with renamex_np(RENAME_EXCL): it fails with EEXIST if target exists and
// never replaces anything.
func moveDynamicNoReplace(source, target string) error {
	return unix.RenamexNp(source, target, unix.RENAME_EXCL)
}
