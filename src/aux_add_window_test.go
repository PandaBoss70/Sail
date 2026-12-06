package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// postTorrent posts one torrent action and returns the recorder.
func postTorrent(a *App, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	a.torrentRoute(w, httptest.NewRequest("POST", "/api/torrents", strings.NewReader(body)))
	return w
}

// pendingIDs lists the ids waiting for an Add window.
func pendingIDs(a *App) []string {
	a.torrentMu.Lock()
	defer a.torrentMu.Unlock()
	out := make([]string, 0, len(a.torrentPending))
	for id := range a.torrentPending {
		out = append(out, id)
	}
	return out
}

// The Add window can be opened, closed and opened again: the second open gets its own waiting item and its own
// page, and the first item going away must not affect it.
func TestAddWindowOpensAgainAfterClose(t *testing.T) {
	old := openTorrentAddWindow
	openTorrentAddWindow = func(a *App, id string) bool { return true }
	defer func() { openTorrentAddWindow = old }()
	a := testApp(t)
	const m1 = `{"Action":"add-window","Magnet":"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"}`
	if w := postTorrent(a, m1); w.Code != 200 {
		t.Fatalf("first open %d: %s", w.Code, w.Body.String())
	}
	first := pendingIDs(a)
	if len(first) != 1 {
		t.Fatalf("first open left %d waiting items, want 1", len(first))
	}
	if w := postTorrent(a, `{"Action":"pending","Name":"`+first[0]+`"}`); w.Code != 200 || !strings.Contains(w.Body.String(), "magnet:?xt=") {
		t.Fatalf("first window could not read its item: %d %s", w.Code, w.Body.String())
	}
	// The first window closes: its item is dropped, as the close path does.
	a.torrentMu.Lock()
	delete(a.torrentPending, first[0])
	a.torrentMu.Unlock()
	if w := postTorrent(a, `{"Action":"pending","Name":"`+first[0]+`"}`); w.Code != 404 {
		t.Fatalf("a closed window's item must be gone, got %d", w.Code)
	}
	// Second open: a fresh item, and the page can read it.
	const m2 = `{"Action":"add-window","Magnet":"magnet:?xt=urn:btih:89abcdef0123456789abcdef0123456789abcdef"}`
	if w := postTorrent(a, m2); w.Code != 200 {
		t.Fatalf("second open %d: %s", w.Code, w.Body.String())
	}
	second := pendingIDs(a)
	if len(second) != 1 || second[0] == first[0] {
		t.Fatalf("second open must get its own item, got %v", second)
	}
	if w := postTorrent(a, `{"Action":"pending","Name":"`+second[0]+`"}`); w.Code != 200 {
		t.Fatalf("second window could not read its item: %d %s", w.Code, w.Body.String())
	}
}

// A fresh process has no waiting items at all, so an id left over from the last run must answer with the
// "no longer valid" message the page shows as text, never with a page that draws nothing.
func TestAddWindowStaleIDAfterRestart(t *testing.T) {
	old := openTorrentAddWindow
	openTorrentAddWindow = func(a *App, id string) bool { return true }
	defer func() { openTorrentAddWindow = old }()
	before := testApp(t)
	postTorrent(before, `{"Action":"add-window","Magnet":"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"}`)
	ids := pendingIDs(before)
	if len(ids) != 1 {
		t.Fatalf("no waiting item to carry over")
	}
	fresh := testApp(t) // a new process: nothing is carried over
	w := postTorrent(fresh, `{"Action":"pending","Name":"`+ids[0]+`"}`)
	if w.Code != 404 {
		t.Fatalf("stale id must be refused, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "no longer valid") {
		t.Fatalf("the refusal must say what happened, got %s", w.Body.String())
	}
	// And the window still opens and works in that fresh process.
	if w := postTorrent(fresh, `{"Action":"add-window","Magnet":"magnet:?xt=urn:btih:89abcdef0123456789abcdef0123456789abcdef"}`); w.Code != 200 {
		t.Fatalf("open in a fresh process: %d %s", w.Code, w.Body.String())
	}
	if got := pendingIDs(fresh); len(got) != 1 {
		t.Fatalf("fresh process did not keep its own item: %v", got)
	}
}
