//go:build windows

package main

import "golang.org/x/sys/windows"

func moveDynamicNoReplace(source, target string) error {
	src, e := windows.UTF16PtrFromString(source)
	if e != nil {
		return e
	}
	dst, e := windows.UTF16PtrFromString(target)
	if e != nil {
		return e
	}
	return windows.MoveFileEx(src, dst, windows.MOVEFILE_WRITE_THROUGH)
}
