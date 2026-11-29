//go:build windows

package main

import "golang.org/x/sys/windows"

// moveNoReplace uses MoveFileEx without MOVEFILE_REPLACE_EXISTING, which fails when dst exists (same volume: the staging folder
// is inside the export folder). Not verified on native Windows.
func moveNoReplace(src, dst string) error {
	s, e := windows.UTF16PtrFromString(src)
	if e != nil {
		return e
	}
	d, e := windows.UTF16PtrFromString(dst)
	if e != nil {
		return e
	}
	return windows.MoveFileEx(s, d, 0)
}
