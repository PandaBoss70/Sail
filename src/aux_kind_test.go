package main

import "testing"

// The pre-player card must open as a window of its own. When its kind was missing from the list it opened as the
// main window: it took the main window handle and had no closer, so it stayed on screen when the player started.
func TestAuxWindowKindCoversEveryWindowThatCanOpen(t *testing.T) {
	base := "http://127.0.0.1:47720/" + "0123456789abcdef0123456789abcdef0123456789abcdef" + "/#"
	for _, kind := range []string{"preflight", "torrentadd", "complete", "playlistdone", "progress", "quality", "watch"} {
		if got := auxWindowKind(base + kind + "=abc|1|name"); got != kind {
			t.Fatalf("address of %s window gives kind %q", kind, got)
		}
	}
	if got := auxWindowKind("http://127.0.0.1:47720/token/"); got != "main" {
		t.Fatalf("the main window address gives kind %q", got)
	}
	if got := auxWindowKind("http://127.0.0.1:47720/token/#"); got != "main" {
		t.Fatalf("an address with an empty fragment gives kind %q", got)
	}
}
