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
	name, _ := syscall.UTF16PtrFromString("Local\\SailDownloads-" + edition + "-" + deviceID())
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
