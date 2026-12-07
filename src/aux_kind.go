package main

import "strings"

// auxWindowKind names the kind of window an address opens. Every kind that can open as its own window has to be
// listed here. A kind that is missing falls through to "main", and that is not a small mistake: the window then
// registers itself as the main window, overwrites the main window handle, takes the main window's saved placement
// and gets no closer - which is exactly how the pre-player card ended up unable to close itself when the player
// started.
func auxWindowKind(address string) string {
	for _, kind := range []string{"preflight", "torrentadd", "complete", "playlistdone", "progress", "quality", "watch"} {
		if strings.Contains(address, "#"+kind+"=") {
			return kind
		}
	}
	return "main"
}
