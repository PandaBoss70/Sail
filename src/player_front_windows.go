//go:build windows

package main

import (
	"syscall"
	"time"
	"unsafe"
)

// bringPlayerToFront waits for the player's window (found by process id) and raises it with focus.
// Best effort: Windows decides in the end, so the player script also sets "on top" for a moment.
func bringPlayerToFront(pid int) {
	user := syscall.NewLazyDLL("user32.dll")
	user.NewProc("AllowSetForegroundWindow").Call(uintptr(pid))
	var found uintptr
	cb := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		var p uint32
		user.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&p)))
		if int(p) != pid {
			return 1
		}
		if vis, _, _ := user.NewProc("IsWindowVisible").Call(hwnd); vis == 0 {
			return 1
		}
		if owner, _, _ := user.NewProc("GetWindow").Call(hwnd, 4); owner != 0 { // GW_OWNER
			return 1
		}
		found = hwnd
		return 0
	})
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		found = 0
		user.NewProc("EnumWindows").Call(cb, 0)
		if found != 0 {
			forceForeground(found)
			time.Sleep(700 * time.Millisecond)
			forceForeground(found)
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
}
