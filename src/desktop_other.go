//go:build !windows && !darwin

package main

import "errors"

func desktopMessage(s string) {}
func runDesktop(address, dir string, hidden bool) error {
	return errors.New("desktop window requires Windows; local engine test mode only")
}

func raiseMainWindow() {}

func showMainBalloon(title, body string) {}
func setMainTrayWindow(hwnd uintptr)     {}
