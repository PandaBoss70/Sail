package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const vtTestKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

type vtFake struct {
	stats      string
	status     int
	submitted  atomic.Int32
	keyHeaders []string
	srv        *httptest.Server
}

func newVTFake(stats string, status int) *vtFake {
	f := &vtFake{stats: stats, status: status}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.keyHeaders = append(f.keyHeaders, r.Header.Get("x-apikey"))
		if f.status != 200 {
			w.WriteHeader(f.status)
			return
		}
		if r.Method == "POST" {
			f.submitted.Add(1)
			w.Write([]byte(`{"data":{"id":"abc123"}}`))
			return
		}
		w.Write([]byte(`{"data":{"attributes":{"status":"completed","stats":` + f.stats + `}}}`))
	}))
	return f
}

func vtApp(t *testing.T, f *vtFake, mode string) (*App, *Job, *atomic.Int32) {
	a := testApp(t)
	a.vtTestBase = f.srv.URL
	a.vtPoll = time.Millisecond
	a.vtTestAllowPrivate = true
	a.state.VirusCheckMode = mode
	var origin atomic.Int32
	o := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin.Add(1)
		w.Write([]byte("file-bytes"))
	}))
	t.Cleanup(o.Close)
	t.Cleanup(f.srv.Close)
	j := &Job{ID: "vt1", URL: o.URL + "/a.bin", Name: "a.bin", Status: "downloading", Running: true, Folder: a.state.Folder, Total: -1, QueueID: "main"}
	a.state.Jobs = []*Job{j}
	return a, j, &origin
}

func runGate(a *App, j *Job) {
	j.Running, j.Status = true, "downloading"
	a.download(context.Background(), j)
}

func TestVirusTotalFlaggedBlocksBeforeAnyDownloadRequest(t *testing.T) {
	f := newVTFake(`{"malicious":3,"suspicious":0,"harmless":50,"undetected":10}`, 200)
	a, j, origin := vtApp(t, f, "always")
	a.mu.Lock()
	if e := a.saveVTKey(vtTestKey); e != nil {
		t.Fatal(e)
	}
	a.mu.Unlock()
	runGate(a, j)
	if j.Status != "error" || j.VTState != "flagged" || origin.Load() != 0 || j.RetryAt != 0 {
		t.Fatalf("flagged must block with no origin request and no auto retry: %+v origin=%d", j, origin.Load())
	}
	if _, e := os.Stat(filepath.Join(a.state.Folder, "a.bin")); e == nil {
		t.Fatal("file exists")
	}
}

func TestVirusTotalCleanProceedsAndIsNotCalledSafe(t *testing.T) {
	f := newVTFake(`{"malicious":0,"suspicious":0,"harmless":50,"undetected":10}`, 200)
	a, j, origin := vtApp(t, f, "always")
	a.mu.Lock()
	a.saveVTKey(vtTestKey)
	a.mu.Unlock()
	runGate(a, j)
	if j.Status != "complete" || origin.Load() == 0 || j.VTState != "no-detections" || j.VTDetail != "url-reputation-only" {
		t.Fatalf("%+v origin=%d", j, origin.Load())
	}
	for _, h := range f.keyHeaders {
		if h != vtTestKey {
			t.Fatal("key header")
		}
	}
	// A resume of the same address does not submit the address again.
	j.Status = "paused"
	n := f.submitted.Load()
	runGate(a, j)
	if f.submitted.Load() != n {
		t.Fatal("resubmitted address")
	}
}

func TestVirusTotalUnknownNeverStartsAndNeverAutoOverrides(t *testing.T) {
	for _, c := range []struct {
		status int
		stats  string
		detail string
	}{{500, `{}`, "http-error"}, {429, `{}`, "rate-limit"}, {403, `{}`, "key-rejected"}, {200, `{"malicious":0,"harmless":0,"undetected":0}`, "no-engine-results"}} {
		f := newVTFake(c.stats, c.status)
		a, j, origin := vtApp(t, f, "always")
		a.mu.Lock()
		a.saveVTKey(vtTestKey)
		a.mu.Unlock()
		runGate(a, j)
		if j.Status != "paused" || j.VTState != "unknown" || j.VTDetail != c.detail || origin.Load() != 0 {
			t.Fatalf("%v: %+v origin=%d", c, j, origin.Load())
		}
		// Only the user's explicit "no" lets it continue.
		if e := a.setVirusChoice(j.ID, "no", j.URL); e != nil {
			t.Fatal(e)
		}
		runGate(a, j)
		if j.Status != "complete" || origin.Load() == 0 {
			t.Fatalf("explicit override should proceed: %+v", j)
		}
	}
}

func TestVirusTotalNoKeyAndNeverAndAskModes(t *testing.T) {
	f := newVTFake(`{"malicious":0,"harmless":9,"undetected":1}`, 200)
	a, j, origin := vtApp(t, f, "always")
	runGate(a, j)
	if j.Status != "paused" || j.VTDetail != "no-key" || origin.Load() != 0 || f.submitted.Load() != 0 {
		t.Fatalf("no key: %+v", j)
	}
	a.state.VirusCheckMode = "never"
	j.VTState = ""
	runGate(a, j)
	if j.Status != "complete" || f.submitted.Load() != 0 {
		t.Fatalf("never must not contact VirusTotal: %+v", j)
	}
	// ask: nothing is sent and nothing starts until the user answers.
	f2 := newVTFake(`{"malicious":0,"harmless":9,"undetected":1}`, 200)
	a2, j2, origin2 := vtApp(t, f2, "ask")
	a2.mu.Lock()
	a2.saveVTKey(vtTestKey)
	a2.mu.Unlock()
	runGate(a2, j2)
	if j2.Status != "paused" || j2.VTState != "choice-needed" || f2.submitted.Load() != 0 || origin2.Load() != 0 {
		t.Fatalf("ask: %+v", j2)
	}
	if e := a2.setVirusChoice(j2.ID, "yes", j2.URL); e != nil || j2.Status != "queued" {
		t.Fatal(e, j2.Status)
	}
	runGate(a2, j2)
	if j2.Status != "complete" || f2.submitted.Load() != 1 {
		t.Fatalf("yes: %+v", j2)
	}
}

func TestVirusTotalKeyStorageAndRedirects(t *testing.T) {
	a := testApp(t)
	a.vtTestBase = "http://127.0.0.1:1" // mock-only enable
	a.mu.Lock()
	if e := a.saveVTKey("short"); e == nil {
		t.Fatal("bad key accepted")
	}
	if e := a.saveVTKey(vtTestKey); e != nil {
		t.Fatal(e)
	}
	a.mu.Unlock()
	raw, _ := os.ReadFile(filepath.Join(a.dir, "state.json"))
	if strings.Contains(string(raw), vtTestKey) {
		t.Fatal("key in state.json")
	}
	b, _ := json.Marshal(a.syncSafeState())
	if strings.Contains(string(b), vtTestKey) || !strings.Contains(string(b), "VirusKeySet") {
		t.Fatal("state exposure")
	}
	a.token = "abc"
	r := httptest.NewRequest("GET", "http://"+a.host+"/abc/state", nil)
	r.Header.Set("X-Sail", "1")
	r.Header.Set("Origin", "http://"+a.host)
	w := httptest.NewRecorder()
	a.handler(w, r)
	if strings.Contains(w.Body.String(), vtTestKey) {
		t.Fatal("state route exposes key")
	}
	// Redirects are not followed: the key header never reaches another host.
	var leaked atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Add(1) }))
	defer other.Close()
	red := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, 302) }))
	defer red.Close()
	a.vtTestBase = red.URL
	res := a.checkVirusTotalURL(context.Background(), DownloadProxy{}, vtTestKey, "https://example.com/x")
	if res.State != "unknown" || leaked.Load() != 0 {
		t.Fatal("redirect followed", res, leaked.Load())
	}
	if e := a.clearVTKey(); e != nil {
		t.Fatal(e)
	}
	if _, ok := a.loadVTKey(); ok || a.state.VirusKeySet {
		t.Fatal("key not cleared")
	}
	if a.saveVirusMode("sometimes") == nil || a.saveVirusMode("ask") != nil {
		t.Fatal("mode validation")
	}
}

func TestVirusTotalHoldsOriginContactBeforeAnswer(t *testing.T) {
	f := newVTFake(`{"malicious":0,"harmless":9,"undetected":1}`, 200)
	a, j, origin := vtApp(t, f, "always")
	a.token = "abc"
	j.Status, j.Running = "pending", false
	post := func(route string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://"+a.host+"/abc/"+route, strings.NewReader(`{"ID":"vt1"}`))
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", "http://"+a.host)
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w
	}
	for _, route := range []string{"metadata", "zip-preview"} {
		if w := post(route); w.Code != 409 || origin.Load() != 0 {
			t.Fatal(route, w.Code, origin.Load())
		}
	}
	a.state.VirusCheckMode = "never"
	post("metadata")
	if origin.Load() == 0 {
		t.Fatal("never mode must keep the review metadata check")
	}
}
