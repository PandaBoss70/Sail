//go:build !windows

package main

import (
	"golang.org/x/sys/unix"
	"os"
)

// The guard file is permanent: unlinking it could let two processes lock
// different inodes under the same name. Kernel ownership ends at process exit.
func lockDynamicGuard(file *os.File) (func() error, error) {
	if e := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		return nil, e
	}
	return func() error { return unix.Flock(int(file.Fd()), unix.LOCK_UN) }, nil
}
