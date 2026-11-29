//go:build windows

package main

import (
	"syscall"
)

// forceForeground brings a window to the front even when another program (such as the browser) is active.
// Windows refuses a plain SetForegroundWindow call from a background process, so the window is first
// restored, attached to the input queue of the current foreground window, raised, and then released.
func forceForeground(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	user := syscall.NewLazyDLL("user32.dll")
	kernel := syscall.NewLazyDLL("kernel32.dll")
	if iconic, _, _ := user.NewProc("IsIconic").Call(hwnd); iconic != 0 {
		user.NewProc("ShowWindow").Call(hwnd, 9) // SW_RESTORE
	} else {
		user.NewProc("ShowWindow").Call(hwnd, 5) // SW_SHOW
	}
	fg, _, _ := user.NewProc("GetForegroundWindow").Call()
	if fg == hwnd {
		return
	}
	var fgThread uintptr
	if fg != 0 {
		fgThread, _, _ = user.NewProc("GetWindowThreadProcessId").Call(fg, 0)
	}
	self, _, _ := kernel.NewProc("GetCurrentThreadId").Call()
	attached := false
	if fgThread != 0 && fgThread != self {
		r, _, _ := user.NewProc("AttachThreadInput").Call(self, fgThread, 1)
		attached = r != 0
	}
	setPos := user.NewProc("SetWindowPos")
	const flags = 0x0001 | 0x0002 | 0x0040 // SWP_NOSIZE | SWP_NOMOVE | SWP_SHOWWINDOW
	topmost := ^uintptr(0)                 // HWND_TOPMOST (-1)
	notTopmost := ^uintptr(1)              // HWND_NOTOPMOST (-2)
	setPos.Call(hwnd, topmost, 0, 0, 0, 0, flags)
	setPos.Call(hwnd, notTopmost, 0, 0, 0, 0, flags)
	user.NewProc("BringWindowToTop").Call(hwnd)
	user.NewProc("SetForegroundWindow").Call(hwnd)
	if attached {
		user.NewProc("AttachThreadInput").Call(self, fgThread, 0)
	}
}
