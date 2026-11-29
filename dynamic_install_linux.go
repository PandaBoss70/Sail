//go:build linux

package main

import "golang.org/x/sys/unix"

func moveDynamicNoReplace(source, target string) error {
	return unix.Renameat2(unix.AT_FDCWD, source, unix.AT_FDCWD, target, unix.RENAME_NOREPLACE)
}
