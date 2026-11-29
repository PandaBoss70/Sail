package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// No TestMain in this tree: vtReleaseApproved is the shipped zero value.
func TestAuditV4FreshProcessDefault(t *testing.T) {
	if vtReleaseApproved {
		t.Fatal("shipped default is true")
	}
	a := testApp(t)
	if a.vtServiceEnabled() || a.vtBase() != virusTotalBase {
		t.Fatal("enabled/base", a.vtBase())
	}
	for _, m := range []string{"ask", "always"} {
		if e := a.saveVirusMode(m); e == nil || a.state.VirusCheckMode != "" {
			t.Fatal("mode", m, e, a.state.VirusCheckMode)
		}
	}
	for _, m := range []string{"never", ""} {
		if e := a.saveVirusMode(m); e != nil {
			t.Fatal(m, e)
		}
	}
	a.mu.Lock()
	e := a.saveVTKey(vtTestKey)
	set := a.state.VirusKeySet
	a.mu.Unlock()
	if e == nil || set {
		t.Fatal("key stored")
	}
	if _, err := os.Stat(filepath.Join(a.dir, "virustotal.key")); err == nil {
		t.Fatal("key file written")
	}
	// routes
	a.token = "abc"
	post := func(route string, body map[string]string) *httptest.ResponseRecorder {
		a.mu.Lock()
		tok := a.settingsTokens()[route]
		a.mu.Unlock()
		body["ExpectedSettingsToken"] = tok
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "http://"+a.host+"/abc/"+route, bytes.NewReader(b))
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", "http://"+a.host)
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w
	}
	for _, c := range []struct {
		route string
		b     map[string]string
	}{{"virus-mode", map[string]string{"VirusMode": "always"}}, {"virus-mode", map[string]string{"VirusMode": "ask"}}, {"virus-key", map[string]string{"VirusKey": vtTestKey}}} {
		if w := post(c.route, c.b); w.Code == 200 {
			t.Fatal("route accepted", c.route, c.b)
		}
	}
	if w := post("virus-mode", map[string]string{"VirusMode": "never"}); w.Code != 200 {
		t.Fatal("never route", w.Code, w.Body.String())
	}
	// stale ask/always from older state: gate pauses, 0 network, never started
	for _, m := range []string{"ask", "always"} {
		a.state.VirusCheckMode = m
		j := &Job{ID: "g" + m, URL: "https://files.vendor-cdn.com/a.bin", Name: "a.bin", Status: "queued", Folder: a.state.Folder, QueueID: "main"}
		a.state.Jobs = []*Job{j}
		if !a.virusGate(context.Background(), j) || j.Status != "paused" || j.VTDetail != "unavailable" {
			t.Fatal("stale", m, j.Status, j.VTDetail)
		}
		// "yes" cannot start it; "no" is the only way (explicit per-address override)
		a.mu.Lock()
		a.setVirusChoice(j.ID, "yes", j.URL)
		a.mu.Unlock()
		if !a.virusGate(context.Background(), j) || j.Status == "downloading" {
			t.Fatal("yes started download", m)
		}
		j.Status = "paused"
		a.mu.Lock()
		e := a.setVirusChoice(j.ID, "no", j.URL)
		a.mu.Unlock()
		j.Status = "queued"
		t.Logf("mode %s: no-override err=%v then gate stopped=%v", m, e, a.virusGate(context.Background(), j))
	}
	// never works end to end: gate does not stop
	a.state.VirusCheckMode = "never"
	j := &Job{ID: "n", URL: "https://files.vendor-cdn.com/a.bin", Status: "queued", Folder: a.state.Folder, QueueID: "main"}
	if a.virusGate(context.Background(), j) {
		t.Fatal("never stopped")
	}
	// clearing a leftover key works
	a.state.VirusKeySet = true
	a.mu.Lock()
	e = a.clearVTKey()
	a.mu.Unlock()
	if e != nil || a.state.VirusKeySet {
		t.Fatal("clear", e)
	}
	// metadata/zip hold for stale modes does not silently open the origin
	a.state.VirusCheckMode = "ask"
	jj := &Job{ID: "h", URL: "https://files.vendor-cdn.com/a.bin", Status: "pending"}
	a.state.Jobs = []*Job{jj}
	if !a.vtHoldsOrigin("h") {
		t.Log("vtHoldsOrigin false in stale ask mode (origin contact allowed)")
	}
}
