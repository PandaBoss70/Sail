package main

import "testing"

// The status window is opened by the page and closed by the Go side, so the closer has to be registered under
// the same key both use, and it must be forgotten once the window is gone.
func TestAuxViewCloser(t *testing.T) {
	id := watchWindowID("abc123", 2, "Reacher.S01E01.1080p.mkv")
	if id != "abc123|2|Reacher.S01E01.1080p.mkv" {
		t.Fatalf("status window id reads wrong: %q", id)
	}
	// A pipe in the name would break the id apart, so it is replaced.
	if got := watchWindowID("h", 0, "a|b"); got != "h|0|a b" {
		t.Fatalf("name with a separator not cleaned: %q", got)
	}
	if watchWindowID("", 0, "x") != "" {
		t.Fatal("no hash should mean no window id")
	}

	closed := 0
	forget := registerAuxViewCloser("watch", id, func() { closed++ })
	if !closeAuxView("watch", id) || closed != 1 {
		t.Fatalf("closing the registered window did not run its closer (closed=%d)", closed)
	}
	// A second close is a no-op, and the wrong kind does not match.
	if closeAuxView("watch", id) {
		t.Fatal("a closed window closed twice")
	}
	if closeAuxView("progress", id) {
		t.Fatal("another kind closed this window")
	}
	// A window that closes by itself forgets its closer, so a later close does nothing.
	forget2 := registerAuxViewCloser("watch", id, func() { closed++ })
	forget2()
	if closeAuxView("watch", id) || closed != 1 {
		t.Fatal("a forgotten window was still closable")
	}
	forget()
}

// The status window is a card: big enough for the backdrop to read, and never a screen-filling window, whatever
// the display scale. On a 1366-wide screen at 150% the scaled size alone would have filled the screen.
func TestStatusWindowSize(t *testing.T) {
	watch := fitWindow("watch", 0, 0, 1920, 1080, 96)
	if watch.Width < 700 || watch.Height < 500 {
		t.Fatalf("status window is too small to read: %dx%d", watch.Width, watch.Height)
	}
	if watch.Width > 1920*65/100 || watch.Height > 1080*80/100 {
		t.Fatalf("status window is bigger than a card: %dx%d", watch.Width, watch.Height)
	}
	// The case he hit: 1366x728 work area at 150%.
	hi := fitWindow("watch", 0, 0, 1366, 728, 144)
	if hi.Width > 1366*65/100+1 || hi.Height > 728*80/100+1 {
		t.Fatalf("status window fills a high-DPI screen: %dx%d of 1366x728", hi.Width, hi.Height)
	}
	if hi.Width < 700 {
		t.Fatalf("status window is too small on a high-DPI screen: %dx%d", hi.Width, hi.Height)
	}
	// It still fits a small screen rather than hanging off it.
	small := fitWindow("watch", 0, 0, 1024, 700, 96)
	if small.Width > 1024 || small.Height > 700 {
		t.Fatalf("status window does not fit a small screen: %dx%d", small.Width, small.Height)
	}
}

// The address the window is opened with is what the closer is keyed by, so the parse has to give it back.
func TestAuxAddressParts(t *testing.T) {
	kind, id := auxAddressParts("http://127.0.0.1:1234/tok/#watch=abc123%7C2%7CReacher.S01E01.mkv")
	if kind != "watch" || id != "abc123|2|Reacher.S01E01.mkv" {
		t.Fatalf("address parsed wrong: kind=%q id=%q", kind, id)
	}
	if k, i := auxAddressParts("http://127.0.0.1:1234/tok/"); k != "" || i != "" {
		t.Fatalf("an address with no window part parsed as %q %q", k, i)
	}
}

// The pre-player card is a window of kind "watch", and the player closes it through this path. The window used to
// register itself as "main" instead, so nothing of kind "watch" was ever registered and the card could not be closed.
func TestCloseAuxViewsOfKindClosesTheWatchCard(t *testing.T) {
	closed := 0
	forget := registerAuxViewCloser("watch", "hash|0|Name", func() { closed++ })
	defer forget()
	if n := closeAuxViewsOfKind("watch"); n != 1 || closed != 1 {
		t.Fatalf("closeAuxViewsOfKind closed %d, the card ran its closer %d times", n, closed)
	}
	if n := closeAuxViewsOfKind("watch"); n != 0 {
		t.Fatalf("a card that is already closed was closed again (%d)", n)
	}
}

// A window that registered under the wrong kind - which is what the card did - is invisible to the close path.
// This pins the failure so it cannot come back silently.
func TestCloseAuxViewsOfKindMissesAWindowRegisteredAsMain(t *testing.T) {
	closed := 0
	forget := registerAuxViewCloser("main", "hash|0|Name", func() { closed++ })
	defer forget()
	if n := closeAuxViewsOfKind("watch"); n != 0 || closed != 0 {
		t.Fatalf("a window registered as main must not be closed by the watch path (%d, %d)", n, closed)
	}
}
