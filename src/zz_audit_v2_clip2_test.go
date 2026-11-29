package main

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func failed(a *App) bool { a.mu.Lock(); defer a.mu.Unlock(); return a.clipFailed }

func TestAuditClip2FailureGenerations(t *testing.T) {
	// returns immediately
	a := testApp(t)
	a.clipFactory = func(ctx context.Context, on func(string)) {}
	a.mu.Lock()
	a.saveClipboardCapture(true)
	a.mu.Unlock()
	waitFor(t, func() bool { return failed(a) })
	// state route reports it
	r := httptest.NewRequest("GET", "http://"+a.host+"/abc/state", nil)
	r.Header.Set("X-Sail", "1")
	w := httptest.NewRecorder()
	a.handler(w, r)
	if !strings.Contains(w.Body.String(), `"clipboardFailed":true`) {
		t.Fatal("state route", w.Body.String()[:200])
	}
	// enable again does NOT restart (documented: off then on)
	runs := 0
	var mu sync.Mutex
	a.clipFactory = func(ctx context.Context, on func(string)) { mu.Lock(); runs++; mu.Unlock(); <-ctx.Done() }
	a.mu.Lock()
	a.saveClipboardCapture(true)
	a.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	t.Logf("enable-while-failed restarts=%d (expected 0; user must toggle off/on)", runs)
	mu.Unlock()
	a.mu.Lock()
	a.saveClipboardCapture(false)
	a.saveClipboardCapture(true)
	a.mu.Unlock()
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return runs == 1 })
	if failed(a) {
		t.Fatal("failure flag not cleared on recovery")
	}
	// panic
	b := testApp(t)
	b.clipFactory = func(ctx context.Context, on func(string)) { panic("boom") }
	b.mu.Lock()
	b.saveClipboardCapture(true)
	b.mu.Unlock()
	waitFor(t, func() bool { return failed(b) })
	// panic inside callback path while a.mu would be held: extraction fine; use feed then panic
	c := testApp(t)
	c.clipFactory = func(ctx context.Context, on func(string)) { on("https://a.example.com/x.zip"); panic("after feed") }
	c.mu.Lock()
	c.saveClipboardCapture(true)
	c.mu.Unlock()
	waitFor(t, func() bool { return failed(c) })
	c.mu.Lock() // would deadlock if a.mu leaked by the panic
	c.mu.Unlock()
}

func TestAuditClip2StaleFailureDoesNotFlagNewGeneration(t *testing.T) {
	for i := 0; i < 200; i++ {
		a := testApp(t)
		release := make(chan struct{})
		gen := 0
		var mu sync.Mutex
		a.clipFactory = func(ctx context.Context, on func(string)) {
			mu.Lock()
			gen++
			g := gen
			mu.Unlock()
			if g == 1 {
				<-ctx.Done()
				<-release // old source returns late, after generation 2 started
				return
			}
			<-ctx.Done()
		}
		a.mu.Lock()
		a.saveClipboardCapture(true)
		a.mu.Unlock()
		waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return gen == 1 })
		a.mu.Lock()
		a.saveClipboardCapture(false)
		a.saveClipboardCapture(true)
		a.mu.Unlock()
		waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return gen == 2 })
		close(release)
		time.Sleep(2 * time.Millisecond)
		if failed(a) {
			t.Fatal("late old-generation return flagged the live generation", i)
		}
		a.mu.Lock()
		a.saveClipboardCapture(false)
		a.mu.Unlock()
		if failed(a) {
			t.Fatal("flag after off")
		}
	}
}

func TestAuditClip2OffWhileFailingNoFlag(t *testing.T) {
	for i := 0; i < 300; i++ {
		a := testApp(t)
		a.clipFactory = func(ctx context.Context, on func(string)) {} // returns at once
		a.mu.Lock()
		a.saveClipboardCapture(true)
		a.saveClipboardCapture(false)
		a.mu.Unlock()
		time.Sleep(time.Millisecond)
		if failed(a) {
			t.Fatal("flag after off", i)
		}
	}
}

func TestAuditClip2CapAndTrim(t *testing.T) {
	s := &clipStore{}
	for i := 0; i < 500; i++ {
		var l []string
		for k := 0; k < clipMaxLinks; k++ {
			l = append(l, fmt.Sprintf("https://h%d-%d.example.com/f.zip", i, k))
		}
		s.offer(l, nil)
	}
	got := s.list()
	if len(got) > clipMaxPending || len(got) != 20 {
		t.Fatal("cap", len(got))
	}
	if !strings.Contains(got[len(got)-1].URL, "h499-9") || strings.Contains(got[0].URL, "h0-") {
		t.Fatal("not newest wins", got[0].URL, got[len(got)-1].URL)
	}
	// expired entries free space; prune under cap
	for in, want := range map[string]string{
		"https://en.wikipedia.org/wiki/Foo_(bar)":   "https://en.wikipedia.org/wiki/Foo_(bar)",
		"(https://en.wikipedia.org/wiki/Foo_(bar))": "https://en.wikipedia.org/wiki/Foo_(bar)",
		"https://a.example.com/x.zip).":             "https://a.example.com/x.zip",
		"https://a.example.com/x.zip.)":             "https://a.example.com/x.zip",
		"https://a.example.com/a(b)c)":              "https://a.example.com/a(b)c",
		"https://a.example.com/x]":                  "https://a.example.com/x",
		"https://a.example.com/q?x=1&y=(2)":         "https://a.example.com/q?x=1&y=(2)",
		"https://a.example.com/x...":                "https://a.example.com/x",
		"\"https://a.example.com/x\"":               "https://a.example.com/x",
		"https://a.example.com/a((b)":               "https://a.example.com/a((b)",
	} {
		g := extractClipboardLinks(in)
		if len(g) != 1 || g[0] != want {
			t.Errorf("%q -> %v want %q", in, g, want)
		}
	}
	// pathological bracket input is bounded in time
	st := time.Now()
	extractClipboardLinks("https://a.example.com/" + strings.Repeat(")", 60000))
	if time.Since(st) > 2*time.Second {
		t.Error("trim quadratic", time.Since(st))
	}
}
