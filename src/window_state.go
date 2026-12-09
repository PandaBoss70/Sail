package main

import (
	"path/filepath"
)

// The main window remembers its size and position between starts (window-state.json in the Sail data folder).
type savedWindow struct {
	X, Y, Width, Height int
	Maximized           bool
}

const windowStateFile = "window-state.json"

// loadSavedWindow reads the remembered window placement. A file that cannot be read is moved aside and the window opens
// at its default place: a remembered size must never be a reason for the window not to open.
func loadSavedWindow(dir string) (savedWindow, bool) {
	var s savedWindow
	found, _ := readStateFileJSON(filepath.Join(dir, windowStateFile), "WINDOW", "the saved window size and position", &s)
	return s, found
}

func storeSavedWindow(dir string, s savedWindow) error {
	return writeStateFileJSON(filepath.Join(dir, windowStateFile), s, "")
}

// usableSavedWindow accepts a remembered window only when it is large enough and still on a screen that exists.
func usableSavedWindow(s savedWindow, minWidth, minHeight int, onScreen func(x, y, w, h int) bool) bool {
	if s.Width < minWidth || s.Height < minHeight || s.Width > 20000 || s.Height > 20000 {
		return false
	}
	if s.X < -20000 || s.Y < -20000 || s.X > 20000 || s.Y > 20000 {
		return false
	}
	return onScreen != nil && onScreen(s.X, s.Y, s.Width, s.Height)
}
