package main

import "sync/atomic"

// mainWindowThread is the OS thread that creates and owns the main window. main.go records it next
// to the window creation call, because the folder picker must never run on that thread: the
// dialog's modal loop would take the window, the page polls and the extension bridge down with it.
// Zero means it has not been recorded yet.
var mainWindowThread atomic.Uint64

// folderAttempt is one try at showing the folder picker on a thread of its own.
type folderAttempt struct {
	Thread       uint64 // OS thread the attempt ran on
	WindowThread bool   // the attempt landed on the main window thread, so no dialog was opened
	COMFailed    bool   // COM could not be set up on that thread
	Path         string // the folder the user chose
	Cancelled    bool   // the user closed the dialog without choosing a folder
	Err          error  // the dialog could not be shown or could not return a folder
}

// onWindowThread reports whether an attempt landed on the thread that owns the main window.
// An unknown window thread (zero) matches nothing.
func onWindowThread(thread, window uint64) bool {
	return window != 0 && thread == window
}

// folderStep is what to do with one attempt's result.
type folderStep int

const (
	// folderUse keeps the attempt's answer.
	folderUse folderStep = iota
	// folderRetry tries once more on a fresh goroutine, after a first attempt on the window thread.
	folderRetry
	// folderFallback runs the original in-request path, which can freeze the window as it does today.
	folderFallback
)

// decideFolderStep decides what follows one attempt. A chosen folder and a cancel are answers. A
// clash with the main window thread is retried once and then given up on. Everything else (COM
// setup failed, the dialog failed, no path and no cancel) falls back to the path Sail uses today,
// so the worst case stays the freeze that already happens, never a picker that cannot open or
// cannot return a folder.
func decideFolderStep(first bool, a folderAttempt) folderStep {
	if a.WindowThread {
		if first {
			return folderRetry
		}
		return folderFallback
	}
	if a.COMFailed || a.Err != nil {
		return folderFallback
	}
	if a.Cancelled {
		return folderUse
	}
	if a.Path == "" {
		return folderFallback
	}
	return folderUse
}

// describe names an attempt's outcome for the application log.
func (a folderAttempt) describe() string {
	switch {
	case a.WindowThread:
		return "landed on the main window thread"
	case a.COMFailed:
		return "COM setup failed"
	case a.Err != nil:
		return "error: " + a.Err.Error()
	case a.Cancelled:
		return "cancelled"
	case a.Path == "":
		return "no path and no cancel"
	}
	return "chose a folder"
}

// chooseFolder shows the folder picker without letting the dialog's modal loop take over the
// thread that owns the main window. The dialog runs on a goroutine that locks a thread of its own;
// if that thread turns out to be the window's, it is tried once more on a fresh goroutine, and if
// that fails too the original in-request path runs as before. Same dialog, same initial folder,
// same recent folders, same result.
func chooseFolder(initial string) (string, error) {
	first := folderAttemptOnOwnThread(initial)
	got := first
	attempts := 1
	if decideFolderStep(true, got) == folderRetry {
		got = folderAttemptOnOwnThread(initial)
		attempts++
	}
	if decideFolderStep(false, got) == folderUse {
		if got.Cancelled {
			return "", nil
		}
		return got.Path, nil
	}
	sailLogC("UI", "choose-folder: the picker could not run off the main window thread (attempts %d, first: %s, last: %s); showing it on the request's own thread as before", attempts, first.describe(), got.describe())
	return chooseFolderHere(initial)
}
