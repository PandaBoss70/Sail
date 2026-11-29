package main

import "testing"

func TestTrayPolicy(t *testing.T) {
	for _, k := range []string{"main", "progress"} {
		if !trayHidesWindow(0x10, 0, k) {
			t.Fatal("close must hide the " + k + " window to the tray")
		}
	}
	for _, k := range []string{"preflight", "quality", "complete"} {
		if trayHidesWindow(0x10, 0, k) {
			t.Fatal("close must really close the " + k + " window")
		}
		if !trayHidesWindow(5, 1, k) {
			t.Fatal("minimize keeps hiding the " + k + " window as before")
		}
	}
	if trayHidesWindow(5, 1, "main") {
		t.Fatal("minimizing the main window must stay on the taskbar")
	}
	if !trayHidesWindow(5, 1, "progress") {
		t.Fatal("minimizing a progress window must hide it to the tray")
	}
	for _, k := range []string{"main", "progress", "quality"} {
		if trayHidesWindow(5, 0, k) || trayHidesWindow(5, 2, k) || trayHidesWindow(0x112, 0xF020, k) {
			t.Fatal("restore, maximize or other messages must not hide")
		}
	}
}
