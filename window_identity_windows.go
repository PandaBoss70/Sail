//go:build windows

package main

import (
	"crypto/sha256"
	"fmt"
	"syscall"
	"unsafe"
)

// An auxiliary view has one stable OS identity without exposing its private URL.
func auxiliaryIdentity(address string) string {
	return fmt.Sprintf("SailView-%x", sha256.Sum256([]byte(address)))
}
func ownAuxiliaryView(address string) (func(), bool) {
	key, _ := syscall.UTF16PtrFromString(auxiliaryIdentity(address))
	kernel := syscall.NewLazyDLL("kernel32.dll")
	user := syscall.NewLazyDLL("user32.dll")
	h, _, e := kernel.NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(key)))
	if h == 0 {
		return func() {}, false
	}
	if e == syscall.Errno(183) {
		callback := syscall.NewCallback(func(hwnd, unused uintptr) uintptr {
			found, _, _ := user.NewProc("GetPropW").Call(hwnd, uintptr(unsafe.Pointer(key)))
			if found != 0 {
				user.NewProc("ShowWindow").Call(hwnd, 9)
				forceForeground(hwnd)
				return 0
			}
			return 1
		})
		user.NewProc("EnumWindows").Call(callback, 0)
		kernel.NewProc("CloseHandle").Call(h)
		return func() {}, false
	}
	return func() { kernel.NewProc("CloseHandle").Call(h) }, true
}
func markAuxiliaryView(hwnd uintptr, address string) func() {
	key, _ := syscall.UTF16PtrFromString(auxiliaryIdentity(address))
	user := syscall.NewLazyDLL("user32.dll")
	user.NewProc("SetPropW").Call(hwnd, uintptr(unsafe.Pointer(key)), 1)
	return func() { user.NewProc("RemovePropW").Call(hwnd, uintptr(unsafe.Pointer(key))) }
}
