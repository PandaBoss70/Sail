//go:build darwin

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// macOS has no /proc/self/fd and no linkat(AT_EMPTY_PATH), so a name cannot be given to an open handle directly. The
// publish here asks the kernel for the handle's current path (fcntl F_GETPATH), links that path, and then proves the new
// name is the same inode as the handle (device and inode number). The guarantee gap against Linux is the window between
// F_GETPATH and the link: a process that can rename inside the stage folder could swap another file in at that path in
// between. That swap is caught after the link (the inode check fails and the new name is removed again), so the wrong
// bytes are never left published, but for that instant the final name exists for a file that is not ours.

// darwinLinkat is unix.Linkat; a variable only so a test can simulate a volume without hard links.
var darwinLinkat = unix.Linkat

// openExclusiveStage creates dir/name with O_EXCL through a handle on dir. It fails if anything already has that name.
func openExclusiveStage(dir, name string) (*os.File, error) {
	root, e := os.OpenRoot(dir)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	return root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
}

// currentPath returns the path the kernel currently has for the file behind f (fcntl F_GETPATH). It follows the inode:
// after a rename it reports the new name.
func currentPath(f *os.File) (string, error) {
	var buf [unix.PathMax]byte // MAXPATHLEN, the size F_GETPATH writes into
	// x/sys has no F_GETPATH wrapper. FcntlFlock is its libc fcntl call with a pointer argument; the buffer is larger
	// than Flock_t, so the conversion is valid, and the kernel only writes a NUL-terminated path into it.
	if e := unix.FcntlFlock(f.Fd(), unix.F_GETPATH, (*unix.Flock_t)(unsafe.Pointer(&buf[0]))); e != nil {
		return "", e
	}
	n := bytes.IndexByte(buf[:], 0)
	if n <= 0 {
		return "", errors.New("the temporary data has no path")
	}
	return string(buf[:n]), nil
}

func sameInode(a, b *unix.Stat_t) bool { return a.Dev == b.Dev && a.Ino == b.Ino }

func fstatFile(f *os.File) (*unix.Stat_t, error) {
	st := &unix.Stat_t{}
	if e := unix.Fstat(int(f.Fd()), st); e != nil {
		return nil, e
	}
	return st, nil
}

// linkStageNoReplace gives the file behind f the name final, inside the folder of final, without ever replacing anything:
// link(2) fails with EEXIST when final exists, symlinks included, since the new name is never followed. The stage name,
// if it still exists, stays as another hard link to the same inode. On a volume without hard links the stage is renamed
// to final with renameatx_np(RENAME_EXCL) instead, which also never replaces; then the stage name is gone.
func linkStageNoReplace(f *os.File, final string) error {
	want, e := fstatFile(f)
	if e != nil {
		return e
	}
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
	dirfd, name := int(dir.Fd()), filepath.Base(final)
	p, e := currentPath(f)
	if e != nil {
		return e
	}
	// Flags 0: a symlink at p is linked as itself, never followed, so the inode check below catches it.
	e = darwinLinkat(unix.AT_FDCWD, p, dirfd, name, 0)
	if e == nil {
		got := &unix.Stat_t{}
		if se := unix.Fstatat(dirfd, name, got, unix.AT_SYMLINK_NOFOLLOW); se != nil {
			return se
		}
		if !sameInode(got, want) {
			unix.Unlinkat(dirfd, name, 0)
			return errors.New("the temporary data changed while it was being published")
		}
		return nil
	}
	if !errors.Is(e, unix.ENOTSUP) && !errors.Is(e, unix.EPERM) && !errors.Is(e, unix.EXDEV) {
		return e // EEXIST passes through unchanged so the existing clash handling runs
	}
	// No hard links on this volume (or across volumes, where the rename fails with EXDEV as well). The same swap window
	// as above applies between this check and the rename; RENAME_EXCL still never replaces final.
	got := &unix.Stat_t{}
	if e = unix.Fstatat(unix.AT_FDCWD, p, got, unix.AT_SYMLINK_NOFOLLOW); e != nil {
		return e
	}
	if !sameInode(got, want) {
		return errors.New("the temporary data changed while it was being published")
	}
	return unix.RenameatxNp(unix.AT_FDCWD, p, dirfd, name, unix.RENAME_EXCL)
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

// openUnnamedStage: macOS has no O_TMPFILE, so there is never an unnamed stage; callers fall back to a named one.
func openUnnamedStage(dir string) (*os.File, bool) { return nil, false }

// reopenReadOnly returns a read-only description of the very file behind f. It opens f's current path (F_GETPATH, which
// follows the inode across renames) without following a link and refuses the result unless it is the same inode as f.
// Writes through it fail. O_NONBLOCK only keeps a FIFO swapped in at that path from blocking the open; it has no
// effect on a regular file.
func reopenReadOnly(f *os.File) (*os.File, error) {
	want, e := fstatFile(f)
	if e != nil {
		return nil, e
	}
	p, e := currentPath(f)
	if e != nil {
		return nil, e
	}
	fd, e := unix.Open(p, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	ro := os.NewFile(uintptr(fd), p)
	if got, e := fstatFile(ro); e != nil || !sameInode(got, want) {
		ro.Close()
		return nil, errors.New("the temporary data changed while it was being reopened")
	}
	return ro, nil
}

// openOutputForCheck opens a finished output only to read it, without following a link at the name.
func openOutputForCheck(path string) (*os.File, error) { return openPartForPublish(path, os.O_RDONLY) }

// openExclusiveVerifyCopy stands in for the Windows route so the copy logic can be tested here: exclusive create, 0600.
func openExclusiveVerifyCopy(dir, name string) (*os.File, error) {
	return os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
}
