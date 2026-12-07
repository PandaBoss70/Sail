//go:build windows

package main

import "syscall"

// postCloseWindow asks a window to close itself. A posted WM_CLOSE goes through the window's own message loop, so it
// works even when the page inside it is stuck, which is when a dispatch into it never arrives.
func postCloseWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	const wmClose = 0x0010
	syscall.NewLazyDLL("user32.dll").NewProc("PostMessageW").Call(hwnd, wmClose, 0, 0)
}
