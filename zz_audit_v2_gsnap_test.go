package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAuditSnapshotLeaksViaStateRoute(t *testing.T) {
	a := testApp(t)
	a.token = "abc"
	a.mu.Lock()
	p, _ := a.saveGrabberProject("P", "https://example.com/docs/", 1, "", "")
	tk := scanFor(t, a, "https://example.com/docs/", 1, "finished-limited-scan", "https://example.com/docs/private-path-SECRETTOKEN/a.zip")
	_, e := a.saveGrabberSnapshot(p.ID, tk, time.Now())
	a.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	for _, origin := range []string{"http://" + a.host, "chrome-extension://abcdef"} {
		r := httptest.NewRequest("GET", "http://"+a.host+"/abc/state", nil)
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		a.handler(w, r)
		t.Logf("GET state origin=%s code=%d containsSnapshotURL=%v", origin, w.Code, strings.Contains(w.Body.String(), "SECRETTOKEN"))
	}
	w := grabberCall(a, map[string]interface{}{"Action": "project-list"})
	t.Logf("project-list code=%d containsSnapshotURL=%v", w.Code, strings.Contains(w.Body.String(), "SECRETTOKEN"))
}

func TestAuditStateStripDoesNotMutate(t *testing.T) {
	a := testApp(t)
	a.mu.Lock()
	p, _ := a.saveGrabberProject("P", "https://example.com/docs/", 1, "", "")
	tk := scanFor(t, a, "https://example.com/docs/", 1, "finished-limited-scan", "https://example.com/docs/x")
	a.saveGrabberSnapshot(p.ID, tk, time.Now())
	s := a.syncSafeState()
	t.Logf("copy snapshot nil=%v stored snapshot kept=%v", s.GrabberProjects[0].Snapshot == nil, a.state.GrabberProjects[0].Snapshot != nil)
	a.mu.Unlock()
}

func TestSnapshotURLsNeverInGenericState(t *testing.T) {
	a := testApp(t)
	a.token = "abc"
	a.mu.Lock()
	p, _ := a.saveGrabberProject("P", "https://example.com/docs/", 1, "", "")
	tk := scanFor(t, a, "https://example.com/docs/", 1, "finished-limited-scan", "https://example.com/docs/private-path-SECRETTOKEN/a.zip")
	_, e := a.saveGrabberSnapshot(p.ID, tk, time.Now())
	a.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	for _, origin := range []string{"http://" + a.host, "chrome-extension://abcdef"} {
		r := httptest.NewRequest("GET", "http://"+a.host+"/abc/state", nil)
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		a.handler(w, r)
		if w.Code != 200 || strings.Contains(w.Body.String(), "SECRETTOKEN") {
			t.Fatal("state route leaks snapshot URLs", origin, w.Code)
		}
	}
	if a.state.GrabberProjects[0].Snapshot == nil || len(a.state.GrabberProjects[0].Snapshot.URLs) != 1 {
		t.Fatal("stripping must not mutate the stored snapshot")
	}
	if w := grabberCall(a, map[string]interface{}{"Action": "project-list"}); strings.Contains(w.Body.String(), "SECRETTOKEN") {
		t.Fatal("list leaks")
	}
}
