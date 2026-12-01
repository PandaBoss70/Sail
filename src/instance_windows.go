//go:build windows

package main

import (
	"errors"
	"syscall"
	"unsafe"
)

func singleInstance() (func(), error) {
	dll := syscall.NewLazyDLL("kernel32.dll")
	create := dll.NewProc("CreateMutexW")
	closeH := dll.NewProc("CloseHandle")
	name, _ := syscall.UTF16PtrFromString("Local\\Sail-" + deviceID())
	h, _, e := create.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return nil, e
	}
	if e == syscall.Errno(183) {
		closeH.Call(h)
		return nil, errors.New("Sail is already running. Use its existing window, or close it before restarting.")
	}
	return func() { closeH.Call(h) }, nil
}

// singleInstanceIn is the data-folder lock macOS takes (see instance_darwin.go); Windows relies on the mutex above.
func singleInstanceIn(dir string) (func(), error) { return func() {}, nil }
