package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type vtCap struct {
	mu     sync.Mutex
	bodies []string
	srv    *httptest.Server
}

func newVTCap() *vtCap {
	c := &vtCap{}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.bodies = append(c.bodies, r.Method+" "+r.URL.Path)
		c.mu.Unlock()
		if r.Method == "POST" {
			w.Write([]byte(`{"data":{"id":"abc123"}}`))
			return
		}
		w.Write([]byte(`{"data":{"attributes":{"status":"completed","stats":{"harmless":5,"malicious":0}}}}`))
	}))
	return c
}

const vtKey2 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func vtApp2(t *testing.T, mode, url string) (*App, *Job, *vtCap) {
	c := newVTCap()
	t.Cleanup(c.srv.Close)
	a := testApp(t)
	a.vtTestBase = c.srv.URL
	a.vtPoll = time.Millisecond
	a.state.VirusCheckMode = mode
	a.mu.Lock()
	a.saveVTKey(vtKey2)
	a.mu.Unlock()
	j := &Job{ID: "vt1", URL: url, Name: "a.bin", Status: "queued", Folder: a.state.Folder, Total: -1, QueueID: "main"}
	a.state.Jobs = []*Job{j}
	return a, j, c
}

func TestAuditVT2CheckableBypasses(t *testing.T) {
	a := testApp(t)
	for _, u := range []string{
		"http://192.168.1/a.bin", "http://0x7f.0.0.1/a.bin", "http://127.1/a.bin", "http://[::ffff:c0a8:101]/a.bin", "http://[::1]/a.bin", "http://10.0.0.1.nip.io/a.bin", "http://nas.example.com/a.bin",
		"https://x.example.com/a.bin?a=1;token=SECRET", "https://x.example.com/a.bin;jsessionid=SECRETSESSION", "https://x.example.com/dl/9f8a7b6c5d4e3f2a1b0c/a.bin", "https://x.example.com/a.bin?id=eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abcdefghijk", "https://x.example.com/a.bin?file=report&v=3f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c",
		"https://x.example.com/a.test.bin", "https://host.test/a.bin", "https://host.example/a.bin", "https://host.invalid/a.bin", "https://x.example.com:8443/a.bin",
		"https://x.example.com/data.csv?format=csv", "https://x.example.com/a.bin?keyword=cats", "https://x.example.com/a.bin?author=bob", "https://x.example.com/a.bin?version=2&encoded=1",
	} {
		t.Logf("%-85s -> %q", u, a.vtCheckable(u))
	}
}

func TestAuditVT2NotCheckableOverride(t *testing.T) {
	a, j, c := vtApp2(t, "always", "http://192.168.1.10/a.bin")
	a.vtTestAllowPrivate = false
	a.virusGate(t.Context(), j)
	t.Logf("gate: status=%s vt=%s detail=%s VT contacted=%d", j.Status, j.VTState, j.VTDetail, len(c.bodies))
	a.mu.Lock()
	e := a.setVirusChoice(j.ID, "no", j.URL)
	a.mu.Unlock()
	t.Logf("UI 'Download without checking' for not-checkable -> %v (status now %s)", e, j.Status)
	a.mu.Lock()
	e = a.bulkJobs([]string{j.ID}, "resume")
	a.mu.Unlock()
	t.Logf("resume: %v status=%s", e, j.Status)
	j.Status = "queued"
	a.virusGate(t.Context(), j)
	t.Logf("after resume the gate again: status=%s vt=%s", j.Status, j.VTState)
}

func TestAuditVT2ConsentPersistsAndSpent(t *testing.T) {
	a, j, c := vtApp2(t, "ask", "https://x.example.com/a.bin")
	a.virusGate(t.Context(), j)
	t.Logf("ask: status=%s vt=%s", j.Status, j.VTState)
	a.mu.Lock()
	e := a.setVirusChoice(j.ID, "yes", j.URL)
	a.mu.Unlock()
	stopped := a.virusGate(t.Context(), j)
	t.Logf("yes: err=%v gate stopped=%v vt=%s choice=%s bound=%q VT calls=%d", e, stopped, j.VTState, j.VTChoice, j.VTBoundURL, len(c.bodies))
	n := len(c.bodies)
	// reload from disk
	b, e2 := newApp(a.dir)
	if e2 != nil {
		t.Fatal(e2)
	}
	nj := b.state.Jobs[0]
	b.vtTestBase, b.vtPoll = c.srv.URL, time.Millisecond
	stopped = b.virusGate(t.Context(), nj)
	t.Logf("after reload: persisted choice=%s bound=%q stopped=%v VT new calls=%d", nj.VTChoice, nj.VTBoundURL, stopped, len(c.bodies)-n)
	// URL change
	j.URL = "https://y.example.com/b.bin"
	stopped = a.virusGate(t.Context(), j)
	t.Logf("URL changed: stopped=%v vt=%s", stopped, j.VTState)
	// wrong shown URL
	a.mu.Lock()
	e = a.setVirusChoice(j.ID, "yes", "https://other/")
	a.mu.Unlock()
	t.Logf("stale shown URL: %v", e)
}

func TestAuditVT2OriginAndTokens(t *testing.T) {
	a := testApp(t)
	post := func(route, origin string, body map[string]interface{}) int {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/"+route, bytes.NewReader(b))
		r.Header.Set("X-Sail", "1")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w.Code
	}
	tok := a.settingsTokens()
	t.Logf("tokens present: virus-mode=%v virus-key=%v", tok["virus-mode"] != "", tok["virus-key"] != "")
	t.Logf("ext origin virus-mode w/o token=%d; local origin w/o token=%d; local with token=%d; ext with token=%d; foreign=%d", post("virus-mode", "chrome-extension://x", map[string]interface{}{"VirusMode": "never"}), post("virus-mode", "http://"+a.host, map[string]interface{}{"VirusMode": "never"}), post("virus-mode", "http://"+a.host, map[string]interface{}{"VirusMode": "never", "ExpectedSettingsToken": tok["virus-mode"]}), post("virus-mode", "chrome-extension://x", map[string]interface{}{"VirusMode": "never", "ExpectedSettingsToken": tok["virus-mode"]}), post("virus-mode", "https://evil.example", map[string]interface{}{"VirusMode": "never", "ExpectedSettingsToken": tok["virus-mode"]}))
	t.Logf("no Origin at all, no token=%d", post("virus-key", "", map[string]interface{}{"VirusKey": ""}))
}

func TestAuditVT2KeyTransaction(t *testing.T) {
	a := testApp(t)
	a.mu.Lock()
	a.saveVTKey(vtKey2)
	old := a.dir
	k2 := strings.Repeat("ab", 32)
	a.dir = old + "/nope"
	_, hasBefore := a.loadVTKey()
	a.dir = old
	e := func() error { a.dir = old; return nil }()
	_ = e
	// force save failure by blocking state.tmp
	a.mu.Unlock()
	t.Logf("key set flag=%v loadable=%v", a.state.VirusKeySet, func() bool { _, ok := a.loadVTKey(); return ok }())
	_ = hasBefore
	_ = k2
}
