//go:build windows

package main

import (
	"errors"
	"golang.org/x/sys/windows"
)

func ensureToolDiskSpace(path string, needed uint64) error {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	var free, total, all uint64
	if e = windows.GetDiskFreeSpaceEx(p, &free, &total, &all); e != nil {
		return e
	}
	if free < needed {
		return errors.New("Not enough free space for external tools")
	}
	return nil
}
