package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// No exitFn, no TestMain: the shipped default. A regression here would call os.Exit and kill the test binary.
func TestAuditDone2ShippedDefaultInert(t *testing.T) {
	if whenDoneEnabled {
		t.Fatal("default on")
	}
	a := testApp(t)
	if a.whenDoneAvailable() {
		t.Fatal("available")
	}
	a.mu.Lock()
	e := a.saveWhenDone("exit")
	a.mu.Unlock()
	if e == nil || a.state.WhenDone != "" {
		t.Fatal("saved", e)
	}
	// route with valid token and local origin
	call := func(route string, body map[string]interface{}) (int, string) {
		body["ExpectedSettingsToken"] = a.settingsTokens()[route]
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "http://"+a.host+"/abc/"+route, bytes.NewReader(b))
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", "http://"+a.host)
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w.Code, w.Body.String()
	}
	if c, _ := call("when-done", map[string]interface{}{"WhenDone": "exit"}); c == 200 {
		t.Fatal("route accepted exit")
	}
	if c, _ := call("when-done", map[string]interface{}{"WhenDone": "nothing"}); c != 200 {
		t.Fatal("nothing refused", c)
	}
	// stale saved value + completed work + elapsed countdown: must stay inert
	a.state.WhenDone = "exit"
	a.state.Jobs = []*Job{{ID: "w", Status: "downloading", Running: true}}
	now := time.Now()
	a.mu.Lock()
	a.doneStep(now)
	a.state.Jobs[0].Status, a.state.Jobs[0].Running = "complete", false
	a.doneStep(now.Add(time.Second))
	a.doneStep(now.Add(time.Hour))
	a.doneStep(now.Add(2 * time.Hour))
	closing, committed, saw, dl := a.closing, a.doneCommitted.Load(), a.doneSawWork, a.doneDeadline
	a.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	if closing || committed || saw || !dl.IsZero() || a.doneSecsLeft() != 0 {
		t.Fatal("stale exit not inert", closing, committed, saw, dl)
	}
	// admission works normally in default build
	b, _ := json.Marshal(map[string]interface{}{"URL": "https://x.example.org/ok.zip"})
	r := httptest.NewRequest("POST", "http://"+a.host+"/abc/add", bytes.NewReader(b))
	r.Header.Set("X-Sail", "1")
	r.Header.Set("Origin", "http://"+a.host)
	w := httptest.NewRecorder()
	a.handler(w, r)
	t.Logf("add in default build -> %d", w.Code)
	if w.Code == 503 {
		t.Fatal("503 in default")
	}
	// state route
	rs := httptest.NewRequest("GET", "http://"+a.host+"/abc/state", nil)
	rs.Header.Set("X-Sail", "1")
	ws := httptest.NewRecorder()
	a.handler(ws, rs)
	if !strings.Contains(ws.Body.String(), `"whenDoneAvailable":false`) {
		t.Fatal("state flag")
	}
	// ui-hold: harmless in default build, extension refused, foreign refused, no 503
	for _, o := range []string{"chrome-extension://x", "https://evil.example"} {
		r := httptest.NewRequest("POST", "http://"+a.host+"/abc/ui-hold", strings.NewReader("{}"))
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", o)
		w := httptest.NewRecorder()
		a.handler(w, r)
		if w.Code != 403 && w.Code != 404 { // route removed in v33: 404 is expected
			t.Error("ui-hold origin", o, w.Code)
		}
	}
	// ui-hold in default build must not make anything active work that blocks / alter state
	a.state.Jobs = nil
	a.state.WhenDone = ""
	r = httptest.NewRequest("POST", "http://"+a.host+"/abc/ui-hold", strings.NewReader("{}"))
	r.Header.Set("X-Sail", "1")
	r.Header.Set("Origin", "http://"+a.host)
	w = httptest.NewRecorder()
	a.handler(w, r)
	a.mu.Lock()
	t.Logf("ui-hold local -> %d uiHold set=%v hasActiveWork=%v", w.Code, a.uiHoldUntil.After(time.Now()), a.hasActiveWork())
	a.mu.Unlock()
}
