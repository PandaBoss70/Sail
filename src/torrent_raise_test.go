package main

import (
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A magnet link from the browser extension must bring Sail's window to the front.
func TestTorrentHandoffRaisesWindow(t *testing.T) {
	var n atomic.Int32
	old := raiseMain
	raiseMain = func() { n.Add(1) }
	defer func() { raiseMain = old }()
	a := testApp(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/torrents", strings.NewReader(`{"Action":"handoff","Magnet":"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"}`))
	a.torrentRoute(w, r)
	if w.Code != 200 {
		t.Fatalf("handoff status %d: %s", w.Code, w.Body.String())
	}
	for i := 0; i < 50 && n.Load() == 0; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if n.Load() != 1 {
		t.Fatalf("window was raised %d times, want 1", n.Load())
	}
	w = httptest.NewRecorder()
	a.torrentRoute(w, httptest.NewRequest("POST", "/api/torrents", strings.NewReader(`{"Action":"inbox"}`)))
	if !strings.Contains(w.Body.String(), "magnet:?xt=") {
		t.Fatalf("inbox lost the item: %s", w.Body.String())
	}
	// A refused or invalid hand-off must not raise the window.
	w = httptest.NewRecorder()
	a.torrentRoute(w, httptest.NewRequest("POST", "/api/torrents", strings.NewReader(`{"Action":"handoff","Magnet":"http://x"}`)))
	time.Sleep(100 * time.Millisecond)
	if w.Code != 400 || n.Load() != 1 {
		t.Fatalf("invalid hand-off: status %d, raised %d", w.Code, n.Load())
	}
}

// With a separate Add window available, the hand-off opens it, keeps the item for it, and does not raise the main window.
func TestTorrentHandoffOpensAddWindow(t *testing.T) {
	var opened atomic.Int32
	var got string
	oldOpen, oldRaise := openTorrentAddWindow, raiseMain
	openTorrentAddWindow = func(a *App, id string) bool { opened.Add(1); got = id; return true }
	raiseMain = func() { t.Error("main window raised") }
	defer func() { openTorrentAddWindow, raiseMain = oldOpen, oldRaise }()
	a := testApp(t)
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		a.torrentRoute(w, httptest.NewRequest("POST", "/api/torrents", strings.NewReader(body)))
		return w
	}
	if w := post(`{"Action":"handoff","Magnet":"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"}`); w.Code != 200 || opened.Load() != 1 {
		t.Fatalf("handoff %d opened %d", w.Code, opened.Load())
	}
	w := post(`{"Action":"pending","Name":"` + got + `"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "magnet:?xt=") {
		t.Fatalf("pending: %d %s", w.Code, w.Body.String())
	}
	if post(`{"Action":"pending","Name":"nope"}`).Code != 404 {
		t.Fatal("unknown id must be 404")
	}
	if w := post(`{"Action":"add-window","Magnet":"http://x"}`); w.Code != 400 {
		t.Fatalf("bad add-window %d", w.Code)
	}
	if w := post(`{"Action":"add-window","Magnet":"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"}`); w.Code != 200 || opened.Load() != 2 {
		t.Fatalf("add-window %d opened %d", w.Code, opened.Load())
	}
}
