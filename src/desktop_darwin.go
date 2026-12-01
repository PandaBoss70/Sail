//go:build darwin

package main

import "errors"

// On macOS the Swift host app owns every window. This file only reports to it.

func desktopMessage(s string) { sailLogC("APP", "desktop message: %s", s) }
func runDesktop(address, dir string, hidden bool) error {
	return errors.New("desktop window requires Windows; on macOS the host app shows the windows")
}

func raiseMainWindow() {
	if macHost() {
		hostEmit(hostOut, hostMessage{Op: "raise"})
	}
}

func showMainBalloon(title, body string) {
	if macHost() {
		hostEmit(hostOut, hostMessage{Op: "notify", Title: title, Body: body})
	}
}
func setMainTrayWindow(hwnd uintptr) {}
