//go:build linux

package main

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// renameNoReplaceIn renames old to new inside the open folder with renameat2(RENAME_NOREPLACE): one atomic step that fails if
// new exists and never deletes or overwrites anything. It works relative to the folder handle, not the folder path.
func renameNoReplaceIn(root *os.Root, folder, old, new string) error {
	nr := map[string]uintptr{"amd64": 316, "386": 353, "arm": 382, "arm64": 276, "riscv64": 276, "loong64": 276, "s390x": 347, "mips64": 5311, "mips64le": 5311}[runtime.GOARCH]
	if nr == 0 {
		return os.ErrInvalid
	}
	dir, e := root.Open(".")
	if e != nil {
		return e
	}
	defer dir.Close()
	o, e := syscall.BytePtrFromString(old)
	if e != nil {
		return e
	}
	n, e := syscall.BytePtrFromString(new)
	if e != nil {
		return e
	}
	fd := dir.Fd()
	_, _, errno := syscall.Syscall6(nr, fd, uintptr(unsafe.Pointer(o)), fd, uintptr(unsafe.Pointer(n)), 1, 0)
	if errno != 0 {
		return errno
	}
	return nil
}
