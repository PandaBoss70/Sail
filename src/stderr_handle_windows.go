//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// setStderrHandle points the Windows error handle at the log file too. The Go runtime writes a panic or a fatal error
// straight to that handle, so without this a crash in a goroutine the program does not own is invisible in a window
// build with no console.
func setStderrHandle(f *os.File) {
	windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd()))
}
