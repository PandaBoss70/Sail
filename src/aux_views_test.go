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

// The status window is bigger than the old card so the wide backdrop has room to read.
func TestStatusWindowSize(t *testing.T) {
	watch := fitWindow("watch", 0, 0, 1920, 1080, 96)
	complete := fitWindow("complete", 0, 0, 1920, 1080, 96)
	if watch.Width < 900 || watch.Height < 560 {
		t.Fatalf("status window is too small for a wide backdrop: %dx%d", watch.Width, watch.Height)
	}
	if watch.Width <= complete.Width || watch.Height <= complete.Height {
		t.Fatalf("status window is not larger than the old card: %dx%d vs %dx%d", watch.Width, watch.Height, complete.Width, complete.Height)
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
