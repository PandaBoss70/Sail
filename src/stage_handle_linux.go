//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// openExclusiveStage creates dir/name with O_EXCL through a handle on dir. It fails if anything already has that name.
func openExclusiveStage(dir, name string) (*os.File, error) {
	root, e := os.OpenRoot(dir)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	return root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
}

// linkStageNoReplace gives the open file (the inode behind f, whatever its stage name now points to) the name final,
// inside the folder of final, with linkat through /proc/self/fd. It fails with EEXIST if final exists and never replaces
// or removes anything. The stage name, if it still exists, stays as another hard link to the same inode.
func linkStageNoReplace(f *os.File, final string) error {
	root, e := os.OpenRoot(filepath.Dir(final))
	if e != nil {
		return e
	}
	defer root.Close()
	dir, e := root.Open(".")
	if e != nil {
		return e
	}
	defer dir.Close()
	return unix.Linkat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", f.Fd()), int(dir.Fd()), filepath.Base(final), unix.AT_SYMLINK_FOLLOW)
}

func isCrossDevice(e error) bool { return errors.Is(e, syscall.EXDEV) }

// openPartForPublish opens the part without following a symlink at its name and refuses anything that is not a regular file.
// The check is on the opened handle, so there is no separate check-then-reopen.
func openPartForPublish(path string, flags int) (*os.File, error) {
	f, e := os.OpenFile(path, flags|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	if st, e := f.Stat(); e != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("the temporary data is not a regular file")
	}
	return f, nil
}

// openUnnamedStage creates an unnamed file (O_TMPFILE) on the volume of dir. It has no name that any process could open;
// linkStageNoReplace later gives it its only name. ok is false when the filesystem does not support it.
func openUnnamedStage(dir string) (*os.File, bool) {
	fd, e := unix.Open(dir, unix.O_TMPFILE|unix.O_RDWR|unix.O_CLOEXEC, 0600)
	if e != nil {
		return nil, false
	}
	return os.NewFile(uintptr(fd), filepath.Join(dir, "(unnamed)")), true
}

// reopenReadOnly returns a read-only description of the very file behind f, through f's own descriptor (no name is
// looked up). Writes through it fail.
func reopenReadOnly(f *os.File) (*os.File, error) {
	return os.OpenFile(fmt.Sprintf("/proc/self/fd/%d", f.Fd()), os.O_RDONLY, 0)
}

// openOutputForCheck opens a finished output only to read it, without following a link at the name.
func openOutputForCheck(path string) (*os.File, error) { return openPartForPublish(path, os.O_RDONLY) }

// openExclusiveVerifyCopy stands in for the Windows route so the copy logic can be tested here: exclusive create, 0600.
func openExclusiveVerifyCopy(dir, name string) (*os.File, error) {
	return os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
}

// linkPathNoReplace gives the file at stage the extra name final with a hard link; it never replaces final.
func linkPathNoReplace(stage, final string) error { return os.Link(stage, final) }
