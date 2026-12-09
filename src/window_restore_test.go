package main

import "testing"

// His machine: a 1938x1038 window at -9,-9 was saved on a 125% display whose work area is 1920x1040 in the coordinates
// the process uses. A remembered window bigger than the work area must not be restored; the fitted window is used
// instead, and that one is inside the work area.
func TestSavedWindowBiggerThanTheWorkAreaIsNotRestored(t *testing.T) {
	s := savedWindow{X: -9, Y: -9, Width: 1938, Height: 1038}
	if b, ok := clampSavedWindow(s, 0, 0, 1920, 1040); ok {
		t.Fatalf("restored %dx%d at %d,%d from a saved window wider than the 1920x1040 work area", b.Width, b.Height, b.X, b.Y)
	}
	f := fitWindow("main", 0, 0, 1920, 1040, 96)
	if f.Width > 1920 || f.Height > 1040 || f.X < 0 || f.Y < 0 || f.X+f.Width > 1920 || f.Y+f.Height > 1040 {
		t.Fatalf("fitted window %dx%d at %d,%d does not fit 1920x1040", f.Width, f.Height, f.X, f.Y)
	}
}

// A saved window that fits keeps its size and its place, so he still finds Sail where he left it.
func TestSavedWindowInsideTheWorkAreaKeepsItsPlace(t *testing.T) {
	s := savedWindow{X: 100, Y: 80, Width: 1400, Height: 900}
	b, ok := clampSavedWindow(s, 0, 0, 1920, 1040)
	if !ok || b.X != 100 || b.Y != 80 || b.Width != 1400 || b.Height != 900 {
		t.Fatalf("got %+v ok=%v, want the saved 1400x900 at 100,80", b, ok)
	}
}

// A saved window that fits in size but hangs off the edge is pulled back inside, keeping its size.
func TestSavedWindowIsPulledBackInsideTheWorkArea(t *testing.T) {
	s := savedWindow{X: 1800, Y: 1000, Width: 1400, Height: 900}
	b, ok := clampSavedWindow(s, 0, 0, 1920, 1040)
	if !ok {
		t.Fatal("a saved window that fits in size was refused")
	}
	if b.X < 0 || b.Y < 0 || b.X+b.Width > 1920 || b.Y+b.Height > 1040 {
		t.Fatalf("clamped window %dx%d at %d,%d still hangs off the 1920x1040 work area", b.Width, b.Height, b.X, b.Y)
	}
	if b.Width != 1400 || b.Height != 900 {
		t.Fatalf("clamping changed the size to %dx%d", b.Width, b.Height)
	}
}

// A monitor to the left of the primary has a negative origin; a window saved there stays on that monitor.
func TestSavedWindowOnAMonitorLeftOfThePrimary(t *testing.T) {
	s := savedWindow{X: -1800, Y: 50, Width: 1400, Height: 900}
	b, ok := clampSavedWindow(s, -1920, 0, 1920, 1040)
	if !ok || b.X != -1800 || b.Y != 50 {
		t.Fatalf("got %+v ok=%v, want the saved window kept at -1800,50", b, ok)
	}
}
