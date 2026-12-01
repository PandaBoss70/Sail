//go:build darwin

package main

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// commitSyncCandidateCopy renames source to target inside the open folder with renameatx_np(RENAME_EXCL), which never
// replaces an existing target. On a volume without RENAME_EXCL (exFAT, FAT) the bytes of source are copied into target
// created exclusively (copyNoReplace) and source is then removed, but only while it is still the file that was copied.
// Source is opened first (never through a link, regular files only) and marked as downloaded through that handle, so the
// renamed or copied file carries com.apple.quarantine.
func commitSyncCandidateCopy(root *os.Root, source, target string) error {
	directory, e := root.Open(".")
	if e != nil {
		return e
	}
	defer directory.Close()
	fd := int(directory.Fd())
	f, e := root.OpenFile(source, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return e
	}
	defer f.Close()
	st, e := fstatFile(f)
	if e != nil {
		return e
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return errors.New("Separate copy source is not a regular file")
	}
	quarantineFile(int(f.Fd()), source)
	if e = darwinRenameatx(fd, source, fd, target, unix.RENAME_EXCL); !notSupportedHere(e) {
		return e
	}
	if e = copyNoReplace(f, fd, target); e != nil {
		return e
	}
	got := &unix.Stat_t{}
	if unix.Fstatat(fd, source, got, unix.AT_SYMLINK_NOFOLLOW) == nil && sameInode(got, st) {
		unix.Unlinkat(fd, source, 0)
	}
	return nil
}
func supportsSyncCandidateCopy() bool { return true }
