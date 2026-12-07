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
			// The player must be one frameless Sail window. mpv's own --border=no is not honoured by every
			// Windows build, so the title bar is taken off the window itself once it exists. The resize border
			// stays, so the window can still be sized from its edges; the skin carries close, minimise and drag.
			if !playerNativeFrame {
				makePlayerFrameless(found)
			}
			forceForeground(found)
			time.Sleep(700 * time.Millisecond)
			forceForeground(found)
			if !playerNativeFrame {
				go keepPlayerFrameless(pid)
			}
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// makePlayerFrameless removes the window frame Windows gave the player: the caption, its buttons and the menu,
// while the resize border is kept. mpv's --border=no asks for this too, but not every Windows build applies it,
// and a window with a native title bar on top of the Sail skin is exactly what the player must not look like.
func makePlayerFrameless(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	user := syscall.NewLazyDLL("user32.dll")
	gwlStyle := ^uintptr(0xF) // -16: GWL_STYLE
	const (
		wsCaption     = 0x00C00000
		wsSysMenu     = 0x00080000
		wsMinimizeBox = 0x00020000
		wsMaximizeBox = 0x00010000
		wsThickFrame  = 0x00040000
		swpNoMove     = 0x0002
		swpNoSize     = 0x0001
		swpNoZOrder   = 0x0004
		swpFrameChngd = 0x0020
	)
	get, _, _ := user.NewProc("GetWindowLongPtrW").Call(hwnd, gwlStyle)
	style := uintptr(get)
	want := (style &^ uintptr(wsCaption|wsSysMenu|wsMinimizeBox|wsMaximizeBox)) | uintptr(wsThickFrame)
	if style != want {
		user.NewProc("SetWindowLongPtrW").Call(hwnd, gwlStyle, want)
		user.NewProc("SetWindowPos").Call(hwnd, 0, 0, 0, 0, 0,
			uintptr(swpNoMove|swpNoSize|swpNoZOrder|swpFrameChngd))
	}
}

// keepPlayerFrameless re-applies the frameless style for a few seconds: switching to fullscreen and back makes
// mpv build its window again, and the new one would come back with the frame.
func keepPlayerFrameless(pid int) {
	user := syscall.NewLazyDLL("user32.dll")
	for i := 0; i < 20; i++ {
		time.Sleep(500 * time.Millisecond)
		var target uintptr
		cb := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
			var p uint32
			user.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&p)))
			if int(p) != pid {
				return 1
			}
			if vis, _, _ := user.NewProc("IsWindowVisible").Call(hwnd); vis == 0 {
				return 1
			}
			if owner, _, _ := user.NewProc("GetWindow").Call(hwnd, 4); owner != 0 {
				return 1
			}
			target = hwnd
			return 0
		})
		user.NewProc("EnumWindows").Call(cb, 0)
		if target != 0 {
			makePlayerFrameless(target)
		}
	}
}
