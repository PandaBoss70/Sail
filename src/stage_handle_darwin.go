//go:build darwin

package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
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
// between. That swap is caught after the link: the inode check fails, the call returns an error and removes the new
// name again (only that name, by its directory entry). What is guaranteed is that a publish never reports success for an
// inode other than the handle's, and never replaces an existing file; what is not guaranteed is that the final name never
// points at a foreign file at all: for that instant it does, and if the process dies inside the window the name stays.
//
// Every publish here also marks the file as downloaded (com.apple.quarantine, see quarantine_darwin.go) through the
// handle before it gets its final name, so Gatekeeper checks a downloaded app, installer or script when it is opened.

// darwinLinkat and darwinRenameatx are unix.Linkat and unix.RenameatxNp; variables only so a test can simulate a volume
// without hard links or without RENAME_EXCL (exFAT and FAT on macOS support neither).
var (
	darwinLinkat    = unix.Linkat
	darwinRenameatx = unix.RenameatxNp
)

// notSupportedHere reports the errors macOS returns when a volume cannot do the operation at all (ENOTSUP and
// EOPNOTSUPP are different values on darwin).
func notSupportedHere(e error) bool {
	return errors.Is(e, unix.ENOTSUP) || errors.Is(e, unix.EOPNOTSUPP)
}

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
// to final with renameatx_np(RENAME_EXCL) instead, which also never replaces; then the stage name is gone. On a volume
// with neither (exFAT, FAT) the bytes are copied from f into final created exclusively (copyNoReplace); the stage name
// stays, as with a link.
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
	// Set on the inode, so the linked or renamed name has it too. The copy below marks its own new file.
	quarantineFile(int(f.Fd()), p)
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
	if !notSupportedHere(e) && !errors.Is(e, unix.EPERM) && !errors.Is(e, unix.EXDEV) {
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
	if e = darwinRenameatx(unix.AT_FDCWD, p, dirfd, name, unix.RENAME_EXCL); notSupportedHere(e) {
		return copyNoReplace(f, dirfd, name)
	}
	return e
}

// copyNoReplace is the publish for volumes with neither hard links nor RENAME_EXCL. It creates name in dirfd with
// O_CREAT|O_EXCL|O_NOFOLLOW (EEXIST if anything, a symlink included, has that name; nothing is ever replaced), copies the
// bytes from the handle f (never from a name), syncs, and checks the copy by hash through its own handle against the
// bytes that were read. The access and modification times of f are carried over, so a server date set on the stage
// survives. On any failure the new name is removed again, but only while it is still the file this call created.
// Guarantee gap against a link: final is visible while the copy is being written, and it is a new inode. If the process
// dies (crash, power loss, kill -9) in the middle of the copy, a truncated file stays under the final name; nothing
// removes it on the next start. The verified bytes are still at the stage, and the publish recovery checks the final's
// hash before accepting it, so it refuses that residue (it reports that the file at the destination does not match the
// finished download and keeps both) rather than taking it as finished.
func copyNoReplace(f *os.File, dirfd int, name string) error {
	src, e := fstatFile(f)
	if e != nil {
		return e
	}
	fd, e := unix.Openat(dirfd, name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(src.Mode&0777))
	if e != nil {
		return e // EEXIST passes through unchanged so the existing clash handling runs
	}
	out := os.NewFile(uintptr(fd), name)
	defer out.Close()
	quarantineFile(fd, name)
	fail := func(e error) error {
		if mine, se := fstatFile(out); se == nil {
			got := &unix.Stat_t{}
			if unix.Fstatat(dirfd, name, got, unix.AT_SYMLINK_NOFOLLOW) == nil && sameInode(got, mine) {
				unix.Unlinkat(dirfd, name, 0)
			}
		}
		return e
	}
	read := sha256.New()
	n, e := io.Copy(io.MultiWriter(out, read), io.NewSectionReader(f, 0, src.Size))
	if e == nil && n != src.Size {
		e = io.ErrUnexpectedEOF
	}
	if e == nil {
		e = out.Sync()
	}
	if e != nil {
		return fail(e)
	}
	written := sha256.New()
	if _, e = io.Copy(written, io.NewSectionReader(out, 0, n+1)); e != nil {
		return fail(e)
	}
	if !bytes.Equal(read.Sum(nil), written.Sum(nil)) {
		return fail(errors.New("the copy did not match the temporary data"))
	}
	if e = unix.Futimes(fd, []unix.Timeval{unix.NsecToTimeval(src.Atim.Nano()), unix.NsecToTimeval(src.Mtim.Nano())}); e != nil {
		return fail(e)
	}
	return nil
}

// linkPathNoReplace gives the file at stage the extra name final without replacing anything. It opens stage without
// following a link (regular files only) and marks that handle as downloaded first. Where the volume has no hard links
// (ENOTSUP/EOPNOTSUPP, or EPERM, which some volumes return for link(2) instead) it publishes that handle with
// linkStageNoReplace, which renames with RENAME_EXCL or copies; then stage may be gone (rename) or kept (copy).
func linkPathNoReplace(stage, final string) error {
	f, e := openPartForPublish(stage, os.O_RDONLY)
	if e != nil {
		return e
	}
	defer f.Close()
	quarantineFile(int(f.Fd()), stage)
	e = darwinLinkat(unix.AT_FDCWD, stage, unix.AT_FDCWD, final, 0)
	if e == nil {
		return nil
	}
	if !notSupportedHere(e) && !errors.Is(e, unix.EPERM) {
		return &os.LinkError{Op: "link", Old: stage, New: final, Err: e}
	}
	return linkStageNoReplace(f, final)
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
