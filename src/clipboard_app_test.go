package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Simulated source: the test pushes text through the same callback a native
// listener would use. Nothing here reads a real clipboard.
func simApp(t *testing.T) (*App, chan string, *int32) {
	a := testApp(t)
	feed := make(chan string, 4)
	starts := new(int32)
	a.clipFactory = func(ctx context.Context, on func(string)) {
		atomic.AddInt32(starts, 1)
		for {
			select {
			case <-ctx.Done():
				return
			case s := <-feed:
				on(s)
			}
		}
	}
	return a, feed, starts
}

func waitClip(a *App, n int) []clipCandidate {
	for i := 0; i < 100; i++ {
		if l := a.clip.list(); len(l) == n {
			return l
		}
		time.Sleep(10 * time.Millisecond)
	}
	return a.clip.list()
}

func TestClipboardUnavailableWithoutSource(t *testing.T) {
	a := testApp(t)
	if a.clipAvailable() {
		t.Fatal("no source on this platform")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := a.saveClipboardCapture(true); e == nil || a.state.ClipboardCapture {
		t.Fatal("enabling must be refused")
	}
}

func TestClipboardLifecycleAndPrivacy(t *testing.T) {
	a, feed, starts := simApp(t)
	a.mu.Lock()
	if e := a.saveClipboardCapture(true); e != nil {
		t.Fatal(e)
	}
	a.mu.Unlock()
	feed <- "look https://files.example.org/a.zip now"
	l := waitClip(a, 1)
	if len(l) != 1 {
		t.Fatal("no candidate")
	}
	// Candidates are not in saved state, and nothing was added.
	a.mu.Lock()
	if len(a.state.Jobs) != 0 {
		t.Error("must not auto-add")
	}
	stb, _ := json.Marshal(a.syncSafeState())
	st := string(stb)
	a.mu.Unlock()
	if strings.Contains(st, "files.example.org") {
		t.Error("candidate leaked into general state")
	}
	// Address-bound use, single use.
	a.mu.Lock()
	if _, e := a.clipboardRoute("clipboard-use", false, l[0].ID, "https://other.example.org/"); e == nil {
		t.Error("changed address must fail")
	}
	out, e := a.clipboardRoute("clipboard-use", false, l[0].ID, l[0].URL)
	if e != nil || out["URL"] != l[0].URL {
		t.Error(e)
	}
	if _, e := a.clipboardRoute("clipboard-use", false, l[0].ID, l[0].URL); e == nil {
		t.Error("single use")
	}
	a.mu.Unlock()
	// A link already in the list is not offered.
	a.mu.Lock()
	a.state.Jobs = []*Job{{ID: "x", URL: "https://files.example.org/known.zip"}}
	a.mu.Unlock()
	feed <- "https://files.example.org/known.zip"
	time.Sleep(100 * time.Millisecond)
	if len(a.clip.list()) != 0 {
		t.Error("known link offered")
	}
	// Turning off stops the source, clears candidates and ignores later text.
	feed <- "https://files.example.org/b.zip"
	waitClip(a, 1)
	a.mu.Lock()
	a.saveClipboardCapture(false)
	a.mu.Unlock()
	if len(a.clip.list()) != 0 {
		t.Error("off must clear")
	}
	a.clipOffer(context.Background(), "https://files.example.org/c.zip")
	if len(a.clip.list()) != 0 {
		t.Error("off must not collect")
	}
	// Re-enable starts a fresh source; a failed save rolls back and does not start one.
	n := atomic.LoadInt32(starts)
	a.mu.Lock()
	a.saveClipboardCapture(true)
	a.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	if atomic.LoadInt32(starts) != n+1 {
		t.Errorf("restart %d %d", atomic.LoadInt32(starts), n)
	}
	a.mu.Lock()
	a.saveClipboardCapture(false)
	a.mu.Unlock()
}

func TestClipboardStartupHonorsSavedSetting(t *testing.T) {
	a, feed, _ := simApp(t)
	a.state.ClipboardCapture = true
	a.mu.Lock()
	a.clipSync()
	a.mu.Unlock()
	feed <- "https://files.example.org/s.zip"
	if len(waitClip(a, 1)) != 1 {
		t.Fatal("saved setting must start the source at startup")
	}
	a.mu.Lock()
	a.saveClipboardCapture(false)
	a.mu.Unlock()
}

func TestClipboardRouteRejectsExtensionAndStaleToken(t *testing.T) {
	a, _, _ := simApp(t)
	for _, route := range []string{"clipboard-capture", "clipboard-list"} {
		body := map[string]interface{}{"ClipboardCapture": true}
		if route == "clipboard-capture" {
			body["ExpectedSettingsToken"] = a.settingsTokens()[route]
		}
		code := postRoute(t, a, route, "chrome-extension://x", body)
		if code != 403 {
			t.Errorf("%s ext %d", route, code)
		}
	}
	if code := postRoute(t, a, "clipboard-capture", "http://"+a.host, map[string]interface{}{"ClipboardCapture": true}); code != 409 {
		t.Errorf("no token %d", code)
	}
	if code := postRoute(t, a, "clipboard-capture", "http://"+a.host, map[string]interface{}{"ClipboardCapture": true, "ExpectedSettingsToken": a.settingsTokens()["clipboard-capture"]}); code != 200 {
		t.Errorf("valid %d", code)
	}
	a.mu.Lock()
	a.saveClipboardCapture(false)
	a.mu.Unlock()
}

func postRoute(t *testing.T, a *App, route, origin string, body map[string]interface{}) int {
	t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/"+route, bytes.NewReader(b))
	r.Header.Set("X-Sail", "1")
	r.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	a.handler(w, r)
	return w.Code
}

func TestClipboardSourceFailureIsVisibleAndRecoverable(t *testing.T) {
	a := testApp(t)
	calls := 0
	a.clipFactory = func(ctx context.Context, on func(string)) {
		calls++
		if calls == 1 {
			panic("source broke")
		}
		<-ctx.Done()
	}
	a.mu.Lock()
	a.saveClipboardCapture(true)
	a.mu.Unlock()
	for i := 0; i < 100; i++ {
		a.mu.Lock()
		f := a.clipFailed
		a.mu.Unlock()
		if f {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.mu.Lock()
	if !a.clipFailed {
		t.Fatal("failure must be visible")
	}
	a.saveClipboardCapture(false)
	if a.clipFailed {
		t.Error("off clears failure")
	}
	a.saveClipboardCapture(true)
	a.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	a.mu.Lock()
	if a.clipFailed {
		t.Error("restart must recover")
	}
	a.saveClipboardCapture(false)
	a.mu.Unlock()
}

func TestClipboardNewestWinsAndParens(t *testing.T) {
	s := &clipStore{}
	for i := 0; i < 5; i++ {
		var l []string
		for k := 0; k < clipMaxLinks; k++ {
			l = append(l, "https://h"+string(rune('a'+i))+string(rune('a'+k))+".example.org/f.zip")
		}
		s.offer(l, nil)
	}
	l := s.list()
	if len(l) != clipMaxPending || l[len(l)-1].URL != "https://hej.example.org/f.zip" {
		t.Fatalf("%d %v", len(l), l[len(l)-1])
	}
	for in, want := range map[string]string{"https://en.wikipedia.org/wiki/Foo_(bar)": "https://en.wikipedia.org/wiki/Foo_(bar)", "(https://en.wikipedia.org/wiki/Foo_(bar))": "https://en.wikipedia.org/wiki/Foo_(bar)", "see https://a.example.org/x.zip).": "https://a.example.org/x.zip"} {
		g := extractClipboardLinks(in)
		if len(g) != 1 || g[0] != want {
			t.Errorf("%q -> %v", in, g)
		}
	}
}
