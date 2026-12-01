//go:build darwin

package main

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func openSyncBaselineFile(path string) (*os.File, error) {
	fd, e := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), path)
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("Synchronization baseline requires a regular file")
	}
	return f, nil
}
