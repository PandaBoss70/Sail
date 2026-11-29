//go:build windows

package main

import (
	"errors"
	"golang.org/x/sys/windows"
)

// Refuse every reparse point, including junctions and volume mount points,
// rather than assuming that Go's symlink mode covers every Windows alias.
func validateDynamicPlatformComponent(path string) error {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	attributes, e := windows.GetFileAttributes(p)
	if e != nil {
		return e
	}
	if attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("Dynamic paths cannot contain Windows reparse points")
	}
	return nil
}
