package main

import (
	"fmt"
	"strings"
	"testing"
)

// stubAddWindow makes every hand-off open a window and returns a function that puts the real one back.
func stubAddWindow(t *testing.T) {
	t.Helper()
	old := openTorrentAddWindow
	openTorrentAddWindow = func(a *App, id string) bool { return true }
	t.Cleanup(func() { openTorrentAddWindow = old })
}

func handoff(a *App, n int) int {
	w := postTorrent(a, fmt.Sprintf(`{"Action":"handoff","Magnet":"magnet:?xt=urn:btih:%040x"}`, n))
	return w.Code
}

func readPending(a *App, id string) int {
	return postTorrent(a, `{"Action":"pending","Name":"`+id+`"}`).Code
}

// Every magnet the extension hands over must reach an Add window. Twenty links in a row used to leave twenty
// entries behind (nothing removed them after a window read one), and the cap then refused every later link while
// the browser was still told the link was accepted.
func TestHandoffItemsNeverBlockTheNextLink(t *testing.T) {
	stubAddWindow(t)
	a := testApp(t)
	for i := 0; i < 25; i++ {
		if code := handoff(a, i); code != 200 {
			t.Fatalf("hand-off %d answered %d", i, code)
		}
		ids := pendingIDs(a)
		if len(ids) != 1 {
			t.Fatalf("hand-off %d left %d waiting items, want 1", i, len(ids))
		}
		if code := readPending(a, ids[0]); code != 200 {
			t.Fatalf("Add window %d could not read its item: %d", i, code)
		}
		if left := pendingIDs(a); len(left) != 0 {
			t.Fatalf("item %d stayed after the window read it", i)
		}
	}
}

// A window that never opens must not lock out later links either: the oldest waiting items go, and the newest
// link is still readable.
func TestHandoffAtTheCapDropsTheOldestInsteadOfRefusing(t *testing.T) {
	stubAddWindow(t)
	a := testApp(t)
	var first string
	seen := map[string]bool{}
	for i := 0; i < 21; i++ {
		if code := handoff(a, i); code != 200 {
			t.Fatalf("hand-off %d answered %d", i, code)
		}
		ids := pendingIDs(a)
		if i == 0 {
			first = ids[0]
		}
		if len(ids) > 20 {
			t.Fatalf("hand-off %d left %d waiting items", i, len(ids))
		}
		fresh := false
		for _, id := range ids {
			if !seen[id] {
				fresh = true
			}
			seen[id] = true
		}
		if !fresh {
			t.Fatalf("hand-off %d was dropped: no new waiting item, while the browser was told it was accepted", i)
		}
	}
	ids := pendingIDs(a)
	if len(ids) != 20 {
		t.Fatalf("cap kept %d items, want 20", len(ids))
	}
	if code := readPending(a, ids[0]); code != 200 {
		t.Fatalf("the newest item was not readable: %d", code)
	}
	if code := readPending(a, first); code != 404 {
		t.Fatalf("the oldest item should have been dropped, got %d", code)
	}
}

// One item belongs to one window: a second read of the same name finds nothing.
func TestPendingItemIsHandedOverOnce(t *testing.T) {
	stubAddWindow(t)
	a := testApp(t)
	if code := handoff(a, 1); code != 200 {
		t.Fatalf("hand-off answered %d", code)
	}
	ids := pendingIDs(a)
	if len(ids) != 1 {
		t.Fatalf("waiting items %v", ids)
	}
	if code := readPending(a, ids[0]); code != 200 {
		t.Fatalf("first read %d", code)
	}
	if code := readPending(a, ids[0]); code != 404 {
		t.Fatalf("second read %d, want 404", code)
	}
}

// When no Add window can open, the link goes to the main window's inbox and the browser is still told it was
// taken. When nothing can show it at all, the app must say so, so the browser keeps the link instead of losing it.
func TestHandoffSaysNotTakenWhenNothingCanShowIt(t *testing.T) {
	oldOpen, oldRaise := openTorrentAddWindow, raiseMain
	openTorrentAddWindow = func(a *App, id string) bool { return false }
	raiseMain = func() {}
	t.Cleanup(func() { openTorrentAddWindow, raiseMain = oldOpen, oldRaise })
	a := testApp(t)
	for i := 0; i < 20; i++ {
		if code := handoff(a, i); code != 200 {
			t.Fatalf("hand-off %d with room in the inbox answered %d, want 200", i, code)
		}
	}
	if left := pendingIDs(a); len(left) != 0 {
		t.Fatalf("%d items left waiting with no window to read them", len(left))
	}
	if code := handoff(a, 99); code != 503 {
		t.Fatalf("a link nothing can show answered %d, want 503 so the browser keeps it", code)
	}
}

// The browser is told the link was accepted, and the item waits for the Add window.
func TestHandoffRepliesAccepted(t *testing.T) {
	stubAddWindow(t)
	a := testApp(t)
	w := postTorrent(a, `{"Action":"handoff","Magnet":"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
