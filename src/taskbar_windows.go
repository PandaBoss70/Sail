//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// Progress on the taskbar button, through ITaskbarList3. Any failure leaves the taskbar as it was.
var taskbarList uintptr
var taskbarTried bool

type taskbarGUID struct {
	A uint32
	B uint16
	C uint16
	D [8]byte
}

func taskbarObject() uintptr {
	if taskbarList != 0 || taskbarTried {
		return taskbarList
	}
	taskbarTried = true
	defer func() { _ = recover() }()
	ole := syscall.NewLazyDLL("ole32.dll")
	ole.NewProc("CoInitializeEx").Call(0, 2)
	clsid := taskbarGUID{0x56FDF344, 0xFD6D, 0x11D0, [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}}
	iid := taskbarGUID{0xEA1AFB91, 0x9E28, 0x4B86, [8]byte{0x90, 0xE9, 0x9E, 0x9A, 0x5F, 0x8E, 0xEF, 0xAF}}
	var obj uintptr
	hr, _, _ := ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&clsid)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&obj)))
	if hr != 0 || obj == 0 {
		return 0
	}
	vtable := *(*[11]uintptr)(unsafe.Pointer(*(*uintptr)(unsafe.Pointer(obj))))
	if r, _, _ := syscall.SyscallN(vtable[3], obj); r != 0 { // HrInit
		return 0
	}
	taskbarList = obj
	return obj
}

// setTaskbarProgress runs on the window thread. state is "none", "indeterminate" or "normal"; percent is 0 to 100.
func setTaskbarProgress(hwnd uintptr, state string, percent int) {
	defer func() { _ = recover() }()
	obj := taskbarObject()
	if obj == 0 || hwnd == 0 {
		return
	}
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	vtable := *(*[11]uintptr)(unsafe.Pointer(*(*uintptr)(unsafe.Pointer(obj))))
	syscall.SyscallN(vtable[10], obj, hwnd, uintptr(taskbarProgressFlags(state))) // SetProgressState
	if state == "normal" {
		syscall.SyscallN(vtable[9], obj, hwnd, uintptr(percent), 100) // SetProgressValue
	}
}
