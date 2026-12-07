//go:build !windows

package main

import "errors"

func desktopMessage(s string) {}
func runDesktop(address, dir string, hidden bool) error {
	return errors.New("desktop window requires Windows; local engine test mode only")
}

func raiseMainWindow() {}
func evalInMain(string) {}

func showMainBalloon(title, body string) {}
func setMainTrayWindow(hwnd uintptr)     {}

// mainWindow is 0 off Windows: there is no native Sail window to hang a player tab from.
func mainWindow() uintptr { return 0 }
