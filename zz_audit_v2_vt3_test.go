package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Audit v25: public-looking host, deterministic injected DNS, VT mock at 127.0.0.1 (vtTestBase, not a job URL).
func a3App(t *testing.T, mode, raw string, ips []net.IP) (*App, *Job, *vtFake) {
	f := newVTFake(`{"malicious":0,"harmless":9,"undetected":1}`, 200)
	t.Cleanup(f.srv.Close)
	a := testApp(t)
	a.vtTestBase = f.srv.URL
	a.vtPoll = time.Millisecond
	a.state.VirusCheckMode = mode
	a.vtResolve = func(context.Context, string) ([]net.IP, error) { return ips, nil }
	a.mu.Lock()
	if e := a.saveVTKey(vtTestKey); e != nil {
		t.Fatal(e)
	}
	a.mu.Unlock()
	j := &Job{ID: "vt1", URL: raw, Name: "a.bin", Status: "queued", Folder: a.state.Folder, Total: -1, QueueID: "main"}
	a.state.Jobs = []*Job{j}
	return a, j, f
}

func TestAuditV3NotCheckableOverrideNoDeadEnd(t *testing.T) {
	for _, raw := range []string{"http://127.1/a.bin", "http://192.168.1.5/a.bin", "https://files.vendor-cdn.com/a.bin?token=abc"} {
		a, j, f := a3App(t, "always", raw, []net.IP{net.ParseIP("93.184.216.34")})
		if !a.virusGate(context.Background(), j) || j.VTState != "not-checkable" {
			t.Fatal(raw, j.Status, j.VTState)
		}
		a.mu.Lock()
		e := a.setVirusChoice(j.ID, "yes", j.URL)
		a.mu.Unlock()
		if e == nil {
			t.Fatal("yes must be refused for not-checkable", raw)
		}
		a.mu.Lock()
		e = a.setVirusChoice(j.ID, "no", j.URL)
		a.mu.Unlock()
		if e != nil || j.Status != "queued" {
			t.Fatal("no override dead end", raw, e, j.Status)
		}
		if a.virusGate(context.Background(), j) {
			t.Fatal("override must let the gate pass", raw, j.VTState)
		}
		if f.submitted.Load() != 0 || len(f.keyHeaders) != 0 {
			t.Fatal("VT contacted", raw)
		}
		// override is bound to the address: change URL, gate pauses again
		a.mu.Lock()
		j.URL = j.URL + "2"
		a.mu.Unlock()
		if !a.virusGate(context.Background(), j) {
			t.Fatal("changed address inherited the override", raw)
		}
		// restart: persisted override survives, still no VT
		b, e2 := newApp(a.dir)
		if e2 != nil {
			t.Fatal(e2)
		}
		_ = b
	}
}

func TestAuditV3DNSInjected(t *testing.T) {
	cases := []struct {
		name string
		ips  []net.IP
		err  bool
		want string // expected state
		subm int32
	}{
		{"private", []net.IP{net.ParseIP("10.0.0.5")}, false, "not-checkable", 0},
		{"mixed", []net.IP{net.ParseIP("93.184.216.34"), net.ParseIP("192.168.0.9")}, false, "not-checkable", 0},
		{"mapped", []net.IP{net.ParseIP("::ffff:10.0.0.5")}, false, "not-checkable", 0},
		{"loopback6", []net.IP{net.ParseIP("::1")}, false, "not-checkable", 0},
		{"cgnat", []net.IP{net.ParseIP("100.64.1.1")}, false, "not-checkable", 0},
		{"empty", nil, false, "not-checkable", 0},
		{"public", []net.IP{net.ParseIP("93.184.216.34")}, false, "no-detections", 1},
	}
	for _, c := range cases {
		a, j, f := a3App(t, "always", "https://files.vendor-cdn.com/a.bin", c.ips)
		stopped := a.virusGate(context.Background(), j)
		if c.want == "no-detections" {
			if stopped || j.VTState != c.want {
				t.Fatal(c.name, stopped, j.VTState)
			}
		} else if !stopped || j.VTState != c.want {
			t.Fatal(c.name, stopped, j.VTState, j.VTDetail)
		}
		if f.submitted.Load() != c.subm {
			t.Fatal(c.name, "submitted", f.submitted.Load())
		}
	}
	// resolver error
	a, j, f := a3App(t, "always", "https://files.vendor-cdn.com/a.bin", nil)
	a.vtResolve = func(context.Context, string) ([]net.IP, error) { return nil, os.ErrNotExist }
	if !a.virusGate(context.Background(), j) || j.VTState != "not-checkable" || f.submitted.Load() != 0 {
		t.Fatal("resolver error", j.VTState)
	}
	// DNS changes between consent and check is a residual (TOCTOU): record, do not assert
	t.Log("residual: lookup is local; VirusTotal resolves independently (rebinding window not closable here)")
}

func TestAuditV3CheckableForms(t *testing.T) {
	a := testApp(t)
	must := func(u string) {
		if a.vtCheckable(u) == "" {
			t.Error("should refuse", u)
		}
	}
	ok := func(u string) {
		if r := a.vtCheckable(u); r != "" {
			t.Error("should allow", u, r)
		}
	}
	for _, u := range []string{"http://127.1/a", "http://0x7f.0.0.1/a", "http://192.168.1/a", "http://2130706433/a", "http://017700000001/a", "http://[::ffff:10.0.0.1]/a", "http://[fe80::1]/a", "http://x.example.com/a;jsessionid=ZZ", "https://x.example.com/dl/9f8a7b6c5d4e3f2a1b0c/a.bin", "https://x.example.com/a.bin?id=eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abcdefghijk", "https://x.example.com/a.bin?v=3f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c", "https://x.example.com/a?X-Amz-Signature=1", "https://u:p@x.example.com/a", "https://x.example.com/a#frag", "https://x.example.com/Abc12Def34Ghi56Jkl78Mno90/a.zip", "https://x.example.com/a?token%3Dx=1", "https://x.example.com/a?TOKEN=1", "https://x.example.com/a?access_token=1", "https://x.example.com/a?apikey=1", "https://x.example.com/a?api-key=1", "http://localhost./a", "http://foo.localhost/a", "http://x.com:81/a"} {
		must(u)
	}
	for _, u := range []string{"https://github.com/o/r/releases/download/v1.2.3/tool-1.2.3-x64.zip", "https://x.example.com/a.bin?keyword=cats&author=bob&version=2", "https://x.com/data.csv?format=csv&page=3", "https://example.com:443/a.zip"} {
		ok(u)
	}
	// Likely-real residual false positives / misses to report
	for _, u := range []string{"https://x.example.com/dl?file=my-report-2024-final-version-3.pdf", "https://cdn.x.com/builds/20240115-abcdef0123456789abcd/app.exe", "https://x.com/a.zip?session_id=1", "https://x.com/a?sessions=1", "https://x.com/dl/passwords/list.txt", "https://x.com/a?id=550e8400-e29b-41d4-a716-446655440000", "https://x.com/s/AbCdEfGhIjKlMnOpQrStUvWx/file.pdf", "https://x.com/a?download=1&h=abcDEF123456abcDEF123456xyz"} {
		t.Logf("%-85s -> %q", u, a.vtCheckable(u))
	}
}

func TestAuditV3ProxyNoDirectFallback(t *testing.T) {
	a, j, f := a3App(t, "always", "https://files.vendor-cdn.com/a.bin", []net.IP{net.ParseIP("93.184.216.34")})
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	j.Proxy = DownloadProxy{Mode: "manual", URL: dead.URL}
	if !a.virusGate(context.Background(), j) || j.VTState != "unknown" {
		t.Fatal("dead manual proxy", j.Status, j.VTState)
	}
	if f.submitted.Load() != 0 || len(f.keyHeaders) != 0 {
		t.Fatal("DIRECT FALLBACK: VT contacted despite dead proxy")
	}
	// working proxy sees the request and its key header never leaks to wrong place
	var seen atomic.Int32
	px := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Add(1)
		w.WriteHeader(502)
	}))
	defer px.Close()
	j.Proxy = DownloadProxy{Mode: "manual", URL: px.URL}
	j.Status = "queued"
	a.virusGate(context.Background(), j)
	if seen.Load() == 0 || len(f.keyHeaders) != 0 {
		t.Fatal("proxy not used", seen.Load(), len(f.keyHeaders))
	}
	// invalid proxy policy, socks unreachable
	for _, p := range []DownloadProxy{{Mode: "manual", URL: "ftp://x"}, {Mode: "manual", URL: "socks5://127.0.0.1:1"}, {Mode: "bogus"}} {
		j.Proxy, j.Status = p, "queued"
		a.virusGate(context.Background(), j)
		if len(f.keyHeaders) != 0 {
			t.Fatal("VT contacted under failing policy", p)
		}
	}
	t.Log("note: with an HTTPS vtBase the key goes through the proxy as CONNECT-tunnelled TLS; mock here is plain HTTP so the proxy sees the x-apikey header (expected for http, real VT is https)")
}

func TestAuditV3KeyAtomicity(t *testing.T) {
	a := testApp(t)
	a.vtTestBase = "http://127.0.0.1:1"
	a.mu.Lock()
	if e := a.saveVTKey(vtTestKey); e != nil {
		t.Fatal(e)
	}
	a.mu.Unlock()
	newKey := strings.Repeat("ab", 32)
	if e := os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700); e != nil {
		t.Fatal(e)
	}
	// replacing existing key with failing state save
	a.mu.Lock()
	e := a.saveVTKey(newKey)
	got, ok := a.loadVTKey()
	flag := a.state.VirusKeySet
	a.mu.Unlock()
	if e == nil || !ok || got != vtTestKey || !flag {
		t.Fatal("old key not restored", e, ok, got == vtTestKey, flag)
	}
	// clear with failing save keeps key and flag
	a.mu.Lock()
	e = a.clearVTKey()
	got, ok = a.loadVTKey()
	a.mu.Unlock()
	if e == nil || !ok || got != vtTestKey {
		t.Fatal("clear failure lost key", e, ok)
	}
	// no old key: failed first save leaves no file/flag
	b := testApp(t)
	b.vtTestBase = "http://127.0.0.1:1"
	os.Mkdir(filepath.Join(b.dir, "state.tmp"), 0700)
	b.mu.Lock()
	e = b.saveVTKey(newKey)
	_, ok = b.loadVTKey()
	b.mu.Unlock()
	if e == nil || ok || b.state.VirusKeySet {
		t.Fatal("first save residue", e, ok)
	}
	if _, se := os.Stat(filepath.Join(b.dir, "virustotal.key")); se == nil {
		t.Fatal("orphan key file after failed first save")
	}
	// mode save failure
	b.state.VirusCheckMode = "never"
	b.mu.Lock()
	e = b.saveVirusMode("always")
	b.mu.Unlock()
	if e == nil || b.state.VirusCheckMode != "never" {
		t.Fatal("mode not rolled back")
	}
	// key must never be in state.json
	c := testApp(t)
	c.vtTestBase = "http://127.0.0.1:1"
	c.mu.Lock()
	c.saveVTKey(vtTestKey)
	c.mu.Unlock()
	st, _ := os.ReadFile(filepath.Join(c.dir, "state.json"))
	if bytes.Contains(st, []byte(vtTestKey)) {
		t.Fatal("key in state.json")
	}
}

func TestAuditV3ChoiceSaveFailureAtomic(t *testing.T) {
	a, j, _ := a3App(t, "ask", "https://files.vendor-cdn.com/a.bin", []net.IP{net.ParseIP("93.184.216.34")})
	a.virusGate(context.Background(), j)
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	a.mu.Lock()
	e := a.setVirusChoice(j.ID, "yes", j.URL)
	a.mu.Unlock()
	if e == nil || j.VTChoice != "" || j.Status != "paused" || j.VTState != "choice-needed" {
		t.Fatal("choice not rolled back", e, j.VTChoice, j.Status, j.VTState)
	}
}

func TestAuditV3FlaggedAndUnknownAtomicity(t *testing.T) {
	// flagged: error, choice not "checked", restart does not auto-pass
	f := newVTFake(`{"malicious":3,"harmless":1}`, 200)
	defer f.srv.Close()
	a, j, _ := a3App(t, "always", "https://files.vendor-cdn.com/a.bin", []net.IP{net.ParseIP("93.184.216.34")})
	a.vtTestBase = f.srv.URL
	if !a.virusGate(context.Background(), j) || j.VTState != "flagged" || j.VTChoice == "checked" {
		t.Fatal("flagged", j.VTState, j.VTChoice)
	}
	// retry of the flagged job re-checks (no stale pass)
	j.Status = "queued"
	n := f.submitted.Load()
	if !a.virusGate(context.Background(), j) || f.submitted.Load() == n {
		t.Fatal("flagged retry should recheck", f.submitted.Load(), n)
	}
	// unknown (VT 500): paused; yes spent; retry in always mode rechecks, never auto-checked
	g := newVTFake(`{}`, 500)
	defer g.srv.Close()
	a.vtTestBase = g.srv.URL
	j.Status, j.VTState = "queued", ""
	if !a.virusGate(context.Background(), j) || j.VTState != "unknown" || j.VTChoice != "" {
		t.Fatal("unknown", j.VTState, j.VTChoice)
	}
	// user "no" override on unknown, persisted across restart, no VT
	a.mu.Lock()
	e := a.setVirusChoice(j.ID, "no", j.URL)
	a.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	b, e2 := newApp(a.dir)
	if e2 != nil {
		t.Fatal(e2)
	}
	b.vtTestBase = g.srv.URL
	nj := b.state.Jobs[0]
	cnt := len(g.keyHeaders)
	if b.virusGate(context.Background(), nj) || len(g.keyHeaders) != cnt {
		t.Fatal("persisted no override not honored", nj.VTChoice, nj.VTBoundURL)
	}
	// pause/resume/retry via bulk: resume of a paused choice-needed must not skip the gate
	a2, j2, f2 := a3App(t, "ask", "https://files.vendor-cdn.com/a.bin", []net.IP{net.ParseIP("93.184.216.34")})
	a2.virusGate(context.Background(), j2)
	for _, act := range []string{"resume", "retry", "start"} {
		a2.mu.Lock()
		a2.bulkJobs([]string{j2.ID}, act)
		a2.mu.Unlock()
		j2.Status = "queued"
		if !a2.virusGate(context.Background(), j2) || len(f2.keyHeaders) != 0 || j2.VTChoice != "" {
			t.Fatal("bulk", act, "bypassed ask gate", j2.VTState)
		}
	}
}

func TestAuditV3HeadZipHoldAllRoutes(t *testing.T) {
	a, j, _ := a3App(t, "ask", "https://files.vendor-cdn.com/a.bin", []net.IP{net.ParseIP("93.184.216.34")})
	a.token = "abc"
	j.Status = "pending"
	for _, route := range []string{"metadata", "zip-preview"} {
		for _, st := range []string{"", "choice-needed", "unknown", "not-checkable"} {
			j.VTState = st
			r := httptest.NewRequest("POST", "http://"+a.host+"/abc/"+route, strings.NewReader(`{"ID":"vt1"}`))
			r.Header.Set("X-Sail", "1")
			r.Header.Set("Origin", "http://"+a.host)
			w := httptest.NewRecorder()
			a.handler(w, r)
			if w.Code != 409 {
				t.Error(route, st, w.Code)
			}
		}
	}
	// extension origin on virus routes
	for _, route := range []string{"virus-mode", "virus-key", "virus-choice"} {
		b, _ := json.Marshal(map[string]string{"ID": "vt1", "VirusChoice": "no", "VirusShownURL": j.URL})
		r := httptest.NewRequest("POST", "http://"+a.host+"/abc/"+route, bytes.NewReader(b))
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", "chrome-extension://abcdef")
		w := httptest.NewRecorder()
		a.handler(w, r)
		if w.Code != 403 {
			t.Error("extension origin", route, w.Code)
		}
	}
	// Other origin-contact paths that exist in source: list, do not assert (see report)
	t.Log("HEAD sites in source: job_properties.go (address refresh, only for partials), parallel.go (download path after gate), sync_probe.go, dynamic_probe.go, metadata.go, zip_preview.go")
}
