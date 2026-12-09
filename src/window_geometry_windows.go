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
	// Sail is not DPI-aware, so Windows scales the whole window for it. Passing the monitor DPI here would scale the
	// size a second time: on a 125% screen the window came out wider than the screen and the page inside it rendered
	// 1.25 times too large. The work area is already in the coordinates this process uses, so it is used as it is.
	_ = dpi
	if ok != 0 {
		return fitWindow(kind, int(info.Work.Left), int(info.Work.Top), int(info.Work.Right-info.Work.Left), int(info.Work.Bottom-info.Work.Top), 96)
	}
	var work nativeRect
	ok, _, _ = user.NewProc("SystemParametersInfoW").Call(0x30, 0, uintptr(unsafe.Pointer(&work)), 0)
	if ok != 0 {
		return fitWindow(kind, int(work.Left), int(work.Top), int(work.Right-work.Left), int(work.Bottom-work.Top), 96)
	}
	return fitWindow(kind, 0, 0, 1024, 700, 96)
}
func positionNativeWindow(hwnd uintptr, b windowBounds) {
	syscall.NewLazyDLL("user32.dll").NewProc("SetWindowPos").Call(hwnd, 0, uintptr(b.X), uintptr(b.Y), uintptr(b.Width), uintptr(b.Height), 0x4|0x10)
}

type nativePlacement struct {
	Length, Flags, ShowCmd uint32
	MinPosition            trayPoint
	MaxPosition            trayPoint
	Normal                 nativeRect
}

// restoreMainPlacement puts the main window where it was when Sail last closed, when that place is still on a screen.
// It returns true when the window was maximized. Nothing changes when there is no usable saved place.
func restoreMainPlacement(hwnd uintptr, dir string, b windowBounds) (maximized bool) {
	defer func() {
		if recover() != nil {
			maximized = false
		}
	}()
	s, ok := loadSavedWindow(dir)
	if !ok {
		return false
	}
	user := syscall.NewLazyDLL("user32.dll")
	onScreen := func(x, y, w, h int) bool {
		r := nativeRect{int32(x), int32(y), int32(x + w), int32(y + h)}
		mon, _, _ := user.NewProc("MonitorFromRect").Call(uintptr(unsafe.Pointer(&r)), 0)
		return mon != 0
	}
	if !usableSavedWindow(s, b.MinWidth, b.MinHeight, onScreen) {
		return false
	}
	// His display runs at 125% and Sail is not DPI-aware, so an old saved size can be wider than the work area the
	// process now sees. A remembered window is only restored when it can be made to fit; otherwise the fitted window
	// stands and the oversized size is replaced the next time Sail saves its place.
	work, okWork := nativeMonitorWorkArea(user, s.X, s.Y, s.Width, s.Height)
	if !okWork {
		return false
	}
	placed, okPlaced := clampSavedWindow(s, int(work.Left), int(work.Top), int(work.Right-work.Left), int(work.Bottom-work.Top))
	if !okPlaced {
		return false
	}
	user.NewProc("SetWindowPos").Call(hwnd, 0, uintptr(placed.X), uintptr(placed.Y), uintptr(placed.Width), uintptr(placed.Height), 0x4|0x10)
	return s.Maximized
}

// nativeMonitorWorkArea returns the work area of the monitor a rectangle lands on.
func nativeMonitorWorkArea(user *syscall.LazyDLL, x, y, w, h int) (nativeRect, bool) {
	r := nativeRect{int32(x), int32(y), int32(x + w), int32(y + h)}
	mon, _, _ := user.NewProc("MonitorFromRect").Call(uintptr(unsafe.Pointer(&r)), 2)
	if mon == 0 {
		return nativeRect{}, false
	}
	info := nativeMonitorInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := user.NewProc("GetMonitorInfoW").Call(mon, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return nativeRect{}, false
	}
	return info.Work, true
}

// saveMainPlacement remembers the window's normal (not maximized) size and position, and whether it is maximized.
func saveMainPlacement(hwnd uintptr, dir string) {
	defer func() { _ = recover() }()
	if hwnd == 0 {
		return
	}
	var p nativePlacement
	p.Length = uint32(unsafe.Sizeof(p))
	if ok, _, _ := syscall.NewLazyDLL("user32.dll").NewProc("GetWindowPlacement").Call(hwnd, uintptr(unsafe.Pointer(&p))); ok == 0 {
		return
	}
	w, h := int(p.Normal.Right-p.Normal.Left), int(p.Normal.Bottom-p.Normal.Top)
	if w <= 0 || h <= 0 {
		return
	}
	storeSavedWindow(dir, savedWindow{X: int(p.Normal.Left), Y: int(p.Normal.Top), Width: w, Height: h, Maximized: p.ShowCmd == 3})
}
