package main

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"time"
)

func openServerDateStage(path string) (*os.File, error) {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(h), path)
	var info windows.ByHandleFileInformation
	if e = windows.GetFileInformationByHandle(h, &info); e != nil {
		f.Close()
		return nil, e
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 || info.NumberOfLinks != 1 {
		f.Close()
		return nil, errors.New("Server date requires a single-link regular publishing stage")
	}
	return f, nil
}

// HTTP gives a modification-date claim, not a proven birth date. Windows
// writes that claim to creation+modification fields. Native testing pending.
func setOpenFileServerDate(f *os.File, when time.Time) error {
	var info windows.ByHandleFileInformation
	if e := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); e != nil {
		return e
	}
	if info.NumberOfLinks != 1 {
		return errors.New("Server date requires a single-link regular publishing stage")
	}
	value := windows.NsecToFiletime(when.UnixNano())
	return windows.SetFileTime(windows.Handle(f.Fd()), &value, nil, &value)
}

func linkOpenServerDateStage(f *os.File, stage, final string) error {
	st, e := os.Lstat(stage)
	if e != nil {
		return e
	}
	opened, e := f.Stat()
	if e != nil {
		return e
	}
	if !os.SameFile(st, opened) {
		return errors.New("Publishing stage changed before applying server date")
	}
	return os.Link(stage, final)
}
