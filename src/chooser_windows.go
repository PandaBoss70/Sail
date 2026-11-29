//go:build windows

package main

import (
	"errors"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

type comGUID struct {
	A    uint32
	B, C uint16
	D    [8]byte
}

func comCall(ptr uintptr, index uintptr, args ...uintptr) (uintptr, uintptr, syscall.Errno) {
	table := *(*uintptr)(unsafe.Pointer(ptr))
	fn := *(*uintptr)(unsafe.Pointer(table + index*unsafe.Sizeof(uintptr(0))))
	all := append([]uintptr{ptr}, args...)
	return syscall.SyscallN(fn, all...)
}
func hresultFailed(r uintptr) bool { return int32(r) < 0 }
func chooseFolder(initial string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := syscall.NewLazyDLL("ole32.dll")
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if hresultFailed(hr) {
		return "", errors.New("Folder browser could not open. Enter an absolute path instead.")
	}
	defer ole.NewProc("CoUninitialize").Call()
	cls := comGUID{0xdc1c5a9c, 0xe88a, 0x4dde, [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iid := comGUID{0xd57c7288, 0xd4ad, 0x4768, [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	var dialog uintptr
	hr, _, _ = ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&dialog)))
	if hresultFailed(hr) || dialog == 0 {
		return "", errors.New("Folder browser could not open. Enter an absolute path instead.")
	}
	defer comCall(dialog, 2)
	var options uint32
	comCall(dialog, 10, uintptr(unsafe.Pointer(&options)))
	hr, _, _ = comCall(dialog, 9, uintptr(options|0x20|0x40|0x800|0x02000000))
	if hresultFailed(hr) {
		return "", errors.New("Folder browser could not open. Enter an absolute path instead.")
	}
	if filepath.IsAbs(initial) {
		itemIID := comGUID{0x43826d1e, 0xe718, 0x42ee, [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
		name, _ := syscall.UTF16PtrFromString(initial)
		var item uintptr
		hr, _, _ = syscall.NewLazyDLL("shell32.dll").NewProc("SHCreateItemFromParsingName").Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&itemIID)), uintptr(unsafe.Pointer(&item)))
		if !hresultFailed(hr) && item != 0 {
			comCall(dialog, 12, item)
			comCall(item, 2)
		}
	}
	hr, _, _ = comCall(dialog, 3, 0)
	if uint32(hr) == 0x800704c7 {
		return "", nil
	}
	if hresultFailed(hr) {
		return "", errors.New("Folder browser could not open. Enter an absolute path instead.")
	}
	var result uintptr
	hr, _, _ = comCall(dialog, 20, uintptr(unsafe.Pointer(&result)))
	if hresultFailed(hr) || result == 0 {
		return "", errors.New("Folder browser could not open. Enter an absolute path instead.")
	}
	defer comCall(result, 2)
	var name *uint16
	hr, _, _ = comCall(result, 5, 0x80058000, uintptr(unsafe.Pointer(&name)))
	if hresultFailed(hr) || name == nil {
		return "", errors.New("Folder browser could not open. Enter an absolute path instead.")
	}
	defer ole.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(name)))
	n := 0
	for *(*uint16)(unsafe.Pointer(uintptr(unsafe.Pointer(name)) + uintptr(n)*2)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(name, n)), nil
}
