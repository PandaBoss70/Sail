//go:build darwin

package main

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// singleInstance does nothing on macOS: the lock lives in the data folder, which is not known yet when main calls this.
// main takes it with singleInstanceIn right after the data folder is resolved, before anything in it is read.
func singleInstance() (func(), error) { return func() {}, nil }

// singleInstanceIn holds an exclusive flock on "sail.lock" in the data folder for as long as this process runs. A second
// engine on the same folder (the app opened again from another path, such as the DMG and Applications) gets
// errAlreadyRunning instead of sharing state.json. The kernel drops the lock when the process ends, even after a crash,
// so a stale lock file never blocks a start. The file itself is never removed: removing it would let a later engine lock
// a new inode while an older one still holds the old.
func singleInstanceIn(dir string) (func(), error) {
	f, e := os.OpenFile(filepath.Join(dir, "sail.lock"), os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return nil, e
	}
	if e = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		f.Close()
		if errors.Is(e, unix.EWOULDBLOCK) {
			return nil, errAlreadyRunning
		}
		return nil, e
	}
	return func() {
		unix.Flock(int(f.Fd()), unix.LOCK_UN)
		f.Close()
	}, nil
}
