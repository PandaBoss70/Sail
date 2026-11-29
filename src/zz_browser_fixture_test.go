package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// Browser-evidence fixture only. Runs only when SAIL_FIXTURE_ADDR is set. It
// serves the real handler and a seeding endpoint that stands in for a network
// scan result, so a browser can drive the real save, compare and delete routes.
func TestBrowserFixtureServer(t *testing.T) {
	addr := os.Getenv("SAIL_FIXTURE_ADDR")
	if addr == "" {
		t.Skip("fixture only")
	}
	a := testApp(t)
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	a.host = ln.Addr().String()
	a.token = "fx"
	if _, e := a.saveGrabberProject("Docs", "https://example.com/docs/", 1, "", ""); e != nil {
		t.Fatal(e)
	}
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/seed/") {
			kind := strings.TrimPrefix(r.URL.Path, "/seed/")
			var tk string
			switch kind {
			case "1":
				tk = scanFor(t, a, "https://example.com/docs/", 1, "finished-limited-scan", "https://example.com/docs/a.pdf?id=SECRET1", "https://example.com/docs/b.pdf")
			case "2":
				tk = scanFor(t, a, "https://example.com/docs/", 1, "finished-limited-scan", "https://example.com/docs/a.pdf?id=SECRET1", "https://example.com/docs/c-new.pdf")
			default:
				tk = scanFor(t, a, "https://example.com/docs/", 1, "page-failed-partial", "https://example.com/docs/a.pdf?id=SECRET1")
			}
			fmt.Fprint(w, tk)
			return
		}
		a.handler(w, r)
	})
	go http.Serve(ln, mux)
	fmt.Println("FIXTURE http://" + a.host + "/fx/")
	_ = os.WriteFile(addr, []byte("http://"+a.host+"/"), 0o600)
	time.Sleep(90 * time.Second)
}

// Simulated clipboard source for browser evidence only. Text is injected by
// GET /clip?t=... on this fixture; no real clipboard is ever read.
func TestBrowserFixtureClipboard(t *testing.T) {
	addr := os.Getenv("SAIL_CLIP_FIXTURE_ADDR")
	if addr == "" {
		t.Skip("fixture only")
	}
	a := testApp(t)
	feed := make(chan string, 8)
	a.clipFactory = func(ctx context.Context, on func(string)) {
		for {
			select {
			case <-ctx.Done():
				return
			case s := <-feed:
				on(s)
			}
		}
	}
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	a.host = ln.Addr().String()
	a.token = "fx"
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/clip" {
			feed <- r.URL.Query().Get("t")
			return
		}
		a.handler(w, r)
	}))
	_ = os.WriteFile(addr, []byte("http://"+a.host+"/"), 0o600)
	time.Sleep(150 * time.Second)
}

// Browser evidence for the exit countdown and the clipboard failure notice.
// SIMULATED: the countdown is seeded directly, exit is a no-op, and the
// clipboard source panics on purpose.
func TestBrowserFixtureDone(t *testing.T) {
	addr := os.Getenv("SAIL_DONE_FIXTURE_ADDR")
	if addr == "" {
		t.Skip("fixture only")
	}
	a := testApp(t)
	a.exitFn = func() {}
	a.clipFactory = func(ctx context.Context, on func(string)) { panic("simulated source failure") }
	a.mu.Lock()
	a.state.WhenDone = "exit"
	a.state.ClipboardCapture = true
	a.doneSawWork = true
	a.doneDeadline = time.Now().Add(25 * time.Second)
	a.clipSync()
	a.mu.Unlock()
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	a.host = ln.Addr().String()
	a.token = "fx"
	go http.Serve(ln, http.HandlerFunc(a.handler))
	_ = os.WriteFile(addr, []byte("http://"+a.host+"/"), 0o600)
	time.Sleep(150 * time.Second)
}

// Startup fixture: a fake in-memory Run key (simulated; not Windows).
func TestBrowserFixtureStartup(t *testing.T) {
	addr := os.Getenv("SAIL_STARTUP_FIXTURE_ADDR")
	if addr == "" {
		t.Skip("fixture only")
	}
	a, f := startupApp(t)
	f.has, f.val = true, `"D:\old\Sail.exe" --sail-startup`
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	a.host = ln.Addr().String()
	a.token = "fx"
	go http.Serve(ln, http.HandlerFunc(a.handler))
	_ = os.WriteFile(addr, []byte("http://"+a.host+"/"), 0o600)
	time.Sleep(100 * time.Second)
}

// Saved-login panel fixture: a fake in-memory protector (simulated; NOT DPAPI). Mode corrupt writes an unreadable file.
func TestBrowserFixtureCredentials(t *testing.T) {
	addr := os.Getenv("SAIL_CRED_FIXTURE_ADDR")
	if addr == "" {
		t.Skip("fixture only")
	}
	a := testApp(t)
	if os.Getenv("SAIL_CRED_MODE") != "unavailable" {
		a.credentials = newCredentialStore(t.TempDir(), fakeProtector{real: true})
	}
	if os.Getenv("SAIL_CRED_MODE") == "unavailable" {
	} else if os.Getenv("SAIL_CRED_MODE") == "corrupt" {
		_ = os.WriteFile(a.credentials.path, []byte("{broken"), 0o600)
	} else {
		if _, e := a.credentials.Add("https://files.example.org", "fixtureuser", []byte("fixture-pass-1")); e != nil {
			t.Fatal(e)
		}
	}
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	a.host = ln.Addr().String()
	a.token = "fx"
	go http.Serve(ln, http.HandlerFunc(a.handler))
	_ = os.WriteFile(addr, []byte("http://"+a.host+"/"), 0o600)
	time.Sleep(100 * time.Second)
}
