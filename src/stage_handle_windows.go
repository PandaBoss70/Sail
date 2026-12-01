//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// openExclusiveStage creates dir\name with CREATE_NEW (fails if the name exists) and DELETE access, which a later
// handle-bound rename needs. Share mode is read-only for others; the rename uses this handle's own DELETE access. Not verified on native Windows.
func openExclusiveStage(dir, name string) (*os.File, error) {
	p, e := windows.UTF16PtrFromString(filepath.Join(dir, name))
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE, windows.FILE_SHARE_READ, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if e != nil {
		return nil, e
	}
	return os.NewFile(uintptr(h), filepath.Join(dir, name)), nil
}

type fileRenameInfo struct {
	ReplaceIfExists uint32
	RootDirectory   windows.Handle
	FileNameLength  uint32
	FileName        [1]uint16
}

// linkStageNoReplace renames the file behind the open handle to final with FileRenameInfo and ReplaceIfExists=false:
// the handle, not a name, picks the file, and an existing final is never replaced. Not verified on native Windows.
func linkStageNoReplace(f *os.File, final string) error {
	name, e := windows.UTF16FromString(final)
	if e != nil {
		return e
	}
	name = name[:len(name)-1]
	size := int(unsafe.Offsetof(fileRenameInfo{}.FileName)) + 2*len(name) + 2
	buf := make([]byte, size)
	info := (*fileRenameInfo)(unsafe.Pointer(&buf[0]))
	info.ReplaceIfExists = 0
	info.FileNameLength = uint32(2 * len(name))
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(&buf[unsafe.Offsetof(info.FileName)])), len(name)+1)
	copy(dst, name)
	return windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileRenameInfo, &buf[0], uint32(size))
}

// ERROR_NOT_SAME_DEVICE
func isCrossDevice(e error) bool { return errors.Is(e, windows.Errno(17)) }

// openPartForPublish opens (or creates) the part readable, writable and with DELETE access, which the handle-bound rename
// needs. Other programs may only read it. flags uses the os.O_* values (O_TRUNC is honored). The open does not follow a
// reparse point (symlink or junction) at the name, and a handle that turns out to be a reparse point or a directory is
// refused, judged on the opened handle. Not verified natively.
func openPartForPublish(path string, flags int) (*os.File, error) {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	disp := uint32(windows.OPEN_EXISTING)
	switch {
	case flags&os.O_CREATE != 0 && flags&os.O_TRUNC != 0:
		disp = windows.CREATE_ALWAYS
	case flags&os.O_CREATE != 0:
		disp = windows.OPEN_ALWAYS
	case flags&os.O_TRUNC != 0:
		disp = windows.TRUNCATE_EXISTING
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE, windows.FILE_SHARE_READ, nil, disp, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	var info windows.ByHandleFileInformation
	if e = windows.GetFileInformationByHandle(h, &info); e != nil || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		windows.CloseHandle(h)
		if e == nil {
			e = errors.New("the temporary data is a link or a folder, not a regular file")
		}
		return nil, e
	}
	return os.NewFile(uintptr(h), path), nil
}

func openUnnamedStage(dir string) (*os.File, bool) { return nil, false }

func reopenReadOnly(f *os.File) (*os.File, error) { return nil, errors.ErrUnsupported }

// openOutputForCheck opens a finished output for reading only: no write and no delete access is requested and the others
// keep read, write and delete sharing, so it blocks nothing. It does not follow a reparse point at the name, and a handle
// that is a reparse point or a directory is refused, judged on the opened handle. Not verified natively.
func openOutputForCheck(path string) (*os.File, error) {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	var info windows.ByHandleFileInformation
	if e = windows.GetFileInformationByHandle(h, &info); e != nil || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		windows.CloseHandle(h)
		if e == nil {
			e = errors.New("the video is a link or a folder, not a regular file")
		}
		return nil, e
	}
	return os.NewFile(uintptr(h), path), nil
}

// openExclusiveVerifyCopy creates dir\name with CREATE_NEW and read and write access but no DELETE access, and shares
// only reading. A reader that shares read and write (the usual C runtime default) can open it by name; nobody else can
// write, rename or delete it while this handle is open. Not verified on native Windows.
func openExclusiveVerifyCopy(dir, name string) (*os.File, error) {
	p, e := windows.UTF16PtrFromString(filepath.Join(dir, name))
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if e != nil {
		return nil, e
	}
	return os.NewFile(uintptr(h), filepath.Join(dir, name)), nil
}

// linkPathNoReplace gives the file at stage the extra name final with a hard link; it never replaces final.
func linkPathNoReplace(stage, final string) error { return os.Link(stage, final) }
