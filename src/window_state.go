package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// The main window remembers its size and position between starts (window-state.json in the Sail data folder).
type savedWindow struct {
	X, Y, Width, Height int
	Maximized           bool
}

const windowStateFile = "window-state.json"

func loadSavedWindow(dir string) (savedWindow, bool) {
	b, e := os.ReadFile(filepath.Join(dir, windowStateFile))
	if e != nil {
		return savedWindow{}, false
	}
	var s savedWindow
	if json.Unmarshal(b, &s) != nil {
		return savedWindow{}, false
	}
	return s, true
}

func storeSavedWindow(dir string, s savedWindow) error {
	b, e := json.Marshal(s)
	if e != nil {
		return e
	}
	tmp := filepath.Join(dir, windowStateFile+".tmp")
	if e := os.WriteFile(tmp, b, 0600); e != nil {
		return e
	}
	if e := os.Rename(tmp, filepath.Join(dir, windowStateFile)); e != nil {
		os.Remove(tmp)
		return e
	}
	return nil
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
