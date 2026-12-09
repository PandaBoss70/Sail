package main

import (
	"sync/atomic"
	"time"
)

// The window is a web page: it asks the app for its state every couple of seconds, and every button it draws is a
// request. When the web view stops answering, nothing is logged, because the failure is inside the renderer while the
// app itself is fine. That is how a broken page looks like a crash with no trace. This records the last moment the page
// talked to the app, and the watchdog writes one line when the page goes quiet while the window is still open.
var lastPageRequest atomic.Int64

func notePageRequest() { lastPageRequest.Store(time.Now().UnixNano()) }

// pageLooksDead reports whether the window exists and the page has not talked to the app for longer than quiet.
func pageLooksDead(window uintptr, lastSeen, now time.Time, quiet time.Duration) bool {
	if window == 0 || lastSeen.IsZero() {
		return false
	}
	return now.Sub(lastSeen) > quiet
}

// pageWatchdog writes one line when the page stops answering, and one when it comes back. It changes nothing on its
// own: replacing the web view profile needs the window rebuilt, and that is a separate, deliberate step.
func pageWatchdog(quiet time.Duration) {
	start := time.Now()
	reported := false
	for {
		time.Sleep(5 * time.Second)
		now := time.Now()
		last := time.Unix(0, lastPageRequest.Load())
		if last.IsZero() || last.Before(start) {
			last = start
		}
		if !pageLooksDead(mainWindow(), last, now, quiet) {
			if reported {
				sailLogC("WINDOW", "the page is answering again")
				reported = false
			}
			continue
		}
		if !reported {
			sailLogC("WINDOW", "the page has not answered for %s while the window is open; the web view is not rendering, so its profile may be the problem", quiet)
			reported = true
		}
	}
}
