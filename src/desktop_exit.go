package main

import "sync"

// sailExit is the whole desktop exit, installed by main while the main window is open. The tray's Exit item calls
// it, so closing the window and leaving from the tray end the same way: one bounded shutdown that always ends in
// os.Exit. A window message on its own is not enough, because a window that never closes leaves the process in
// Task Manager and the next start is refused as already running.
var sailExit struct {
	mu sync.Mutex
	fn func()
}

// setSailExitRequest installs the exit the tray asks for, or removes it (nil) when there is no main window left.
func setSailExitRequest(fn func()) {
	sailExit.mu.Lock()
	sailExit.fn = fn
	sailExit.mu.Unlock()
}

// sailExitRequest is the exit the tray must run, or nil when the desktop is not open.
func sailExitRequest() func() {
	sailExit.mu.Lock()
	defer sailExit.mu.Unlock()
	return sailExit.fn
}

// desktopExitFunc returns the one exit of a desktop process: whichever way asks for it first runs exit, and every
// later call does nothing. The window close and the tray item can both arrive, and the shutdown must still run once.
func desktopExitFunc(exit func()) func() {
	var once sync.Once
	return func() { once.Do(exit) }
}
