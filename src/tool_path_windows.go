//go:build windows

package main

import (
	"errors"
	"golang.org/x/sys/windows"
)

func rejectToolReparse(path string) error {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	attrs, e := windows.GetFileAttributes(p)
	if e != nil {
		return e
	}
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("Managed tool reparse points are not allowed")
	}
	return nil
}
