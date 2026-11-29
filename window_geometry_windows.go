//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

type nativeRect struct{ Left, Top, Right, Bottom int32 }
type nativeMonitorInfo struct {
	Size          uint32
	Monitor, Work nativeRect
	Flags         uint32
}

func nativeWindowBounds(kind string) windowBounds {
	user := syscall.NewLazyDLL("user32.dll")
	var pt trayPoint
	user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt)))
	packed := uintptr(uint64(uint32(pt.X)) | uint64(uint32(pt.Y))<<32)
	mon, _, _ := user.NewProc("MonitorFromPoint").Call(packed, 2)
	info := nativeMonitorInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, _ := user.NewProc("GetMonitorInfoW").Call(mon, uintptr(unsafe.Pointer(&info)))
	dpi := uint32(96)
	shcore := syscall.NewLazyDLL("shcore.dll").NewProc("GetDpiForMonitor")
	if shcore.Find() == nil {
		var x, y uint32
		hr, _, _ := shcore.Call(mon, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y)))
		if hr == 0 && x >= 96 {
			dpi = x
		}
	}
	if ok != 0 {
		return fitWindow(kind, int(info.Work.Left), int(info.Work.Top), int(info.Work.Right-info.Work.Left), int(info.Work.Bottom-info.Work.Top), int(dpi))
	}
	var work nativeRect
	ok, _, _ = user.NewProc("SystemParametersInfoW").Call(0x30, 0, uintptr(unsafe.Pointer(&work)), 0)
	if ok != 0 {
		return fitWindow(kind, int(work.Left), int(work.Top), int(work.Right-work.Left), int(work.Bottom-work.Top), int(dpi))
	}
	return fitWindow(kind, 0, 0, 1024, 700, 96)
}
func positionNativeWindow(hwnd uintptr, b windowBounds) {
	syscall.NewLazyDLL("user32.dll").NewProc("SetWindowPos").Call(hwnd, 0, uintptr(b.X), uintptr(b.Y), uintptr(b.Width), uintptr(b.Height), 0x4|0x10)
}
