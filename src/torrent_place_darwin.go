//go:build darwin

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// torrentNoReplace: on macOS a torrent never takes a file name that is already used (see torrent_place.go).
const torrentNoReplace = true

// torrentMoveFile moves one file of a torrent for Set location (and Keep after Stream only) through the same publish
// primitive as direct downloads: the source is opened without following a link (regular files only), marked as
// downloaded, then linked or renamed to its new name without ever replacing anything there, a symlink included; across
// volumes it is copied into a file created with O_EXCL|O_NOFOLLOW. The old name is removed only after that worked.
// A file that cannot be moved stays where it was.
func torrentMoveFile(from, to string) {
	if err := torrentMoveNoReplace(from, to); err != nil {
		sailLogC("TORRENT", "could not move %s: %v", filepath.Base(from), err)
	}
}

func torrentMoveNoReplace(from, to string) error {
	f, err := openPartForPublish(from, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	withOwnerWrite(int(f.Fd()), func() {
		err = linkStageNoReplace(f, to)
		if isCrossDevice(err) {
			var root *os.Root
			if root, err = os.OpenRoot(filepath.Dir(to)); err != nil {
				return
			}
			defer root.Close()
			var d *os.File
			if d, err = root.Open("."); err != nil {
				return
			}
			defer d.Close()
			err = copyNoReplace(f, int(d.Fd()), filepath.Base(to))
		}
	})
	if err != nil {
		return err
	}
	// Linked or copied: the old name is still there. Renamed: it is gone already.
	if e := os.Remove(from); e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return nil
}

// markDownloadedPath marks one file as downloaded from the internet (com.apple.quarantine), as browsers and Sail's
// direct downloads do. The file is opened without following a link; a file that has the mark already keeps it. The
// result is true when the file is a regular file that now carries the mark. A torrent's name.part is marked while it
// is being written: the rename to the final name keeps the inode, so the mark is there the moment the file is done.
func markDownloadedPath(p string) bool {
	fd, err := unix.Open(p, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return false
	}
	if _, e := unix.Fgetxattr(fd, quarantineAttr, nil); e == nil {
		return true
	}
	withOwnerWrite(fd, func() { quarantineFile(fd, p) })
	_, e := unix.Fgetxattr(fd, quarantineAttr, nil)
	return e == nil
}

// withOwnerWrite runs fn with the owner's write permission set on the file behind fd, then puts the mode back. macOS
// refuses to set an extended attribute on a file its owner cannot write, and the torrent library makes each finished
// file read-only. A file Sail cannot change the mode of (not its own) is left as it is and fn runs anyway.
func withOwnerWrite(fd int, fn func()) {
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&0o200 != 0 {
		fn()
		return
	}
	mode := uint32(st.Mode & 0o7777)
	if unix.Fchmod(fd, mode|0o200) != nil {
		fn()
		return
	}
	fn()
	unix.Fchmod(fd, mode)
}

// openReadNoFollow opens p for reading without following a symlink at its name (and without blocking on a FIFO).
func openReadNoFollow(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
