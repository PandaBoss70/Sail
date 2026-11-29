package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type vtCapture struct {
	mu     sync.Mutex
	bodies []string
	srv    *httptest.Server
}

func newVTCapture() *vtCapture {
	c := &vtCapture{}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.bodies = append(c.bodies, r.Method+" "+r.URL.Path+" "+string(b))
		c.mu.Unlock()
		if r.Method == "POST" {
			w.Write([]byte(`{"data":{"id":"abc123"}}`))
			return
		}
		w.Write([]byte(`{"data":{"attributes":{"status":"completed","stats":{"harmless":5,"malicious":0}}}}`))
	}))
	return c
}

func vtAppC(t *testing.T, mode, url string) (*App, *Job, *vtCapture) {
	c := newVTCapture()
	t.Cleanup(c.srv.Close)
	a := testApp(t)
	a.vtTestBase = c.srv.URL
	a.vtPoll = time.Millisecond
	a.vtResolve = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("93.184.216.34")}, nil }
	a.state.VirusCheckMode = mode
	a.mu.Lock()
	a.saveVTKey(vtTestKey)
	a.mu.Unlock()
	j := &Job{ID: "vt1", URL: url, Name: "a.bin", Status: "queued", Folder: a.state.Folder, Total: -1, QueueID: "main"}
	a.state.Jobs = []*Job{j}
	return a, j, c
}

func TestAuditVTDisclosureOfSensitiveURLs(t *testing.T) {
	for _, u := range []string{"https://user:pw@files.example.com/a.bin", "https://files.example.com/a.bin?X-Amz-Signature=SECRETSIG", "https://files.example.com/a.bin?token=abc", "https://files.example.com/a.bin?sv=2020&sig=x", "http://192.168.1.10/private/a.bin", "http://10.0.0.5/a.bin", "http://[::1]/a.bin", "http://localhost/a.bin", "http://intranet/a.bin", "http://nas.local/a.bin", "https://files.example.com:8443/a.bin", "https://files.example.com/a.bin#frag", "ftp://files.example.com/a.bin", "https://files.example.com/p/secret-token-123/a.bin", "https://files.example.com/x/Zq8Lm2Xv9Rt4Ys7Wk1Pn3Bd6Hc5/a.bin"} {
		for _, mode := range []string{"always", "ask"} {
			a, j, c := vtAppC(t, mode, u)
			if mode == "ask" {
				j.VTChoice, j.VTBoundURL = "yes", u
			}
			if !a.virusGate(t.Context(), j) || j.Status != "paused" || j.VTState != "not-checkable" {
				t.Fatalf("%s %s: not refused: %+v", mode, u, j)
			}
			c.mu.Lock()
			n := len(c.bodies)
			c.mu.Unlock()
			if n != 0 {
				t.Fatalf("%s %s reached VirusTotal: %q", mode, u, c.bodies)
			}
			// The only way forward is the user's explicit override, never a strip.
			if e := a.setVirusChoice(j.ID, "yes", j.URL); e == nil {
				t.Fatal("yes accepted for a non-checkable address", u)
			}
		}
	}
	// A public plain address still goes through.
	a, j, c := vtAppC(t, "always", "https://files.example.com/a.bin")
	a.virusGate(t.Context(), j)
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.bodies) == 0 || j.VTState != "no-detections" || !strings.Contains(c.bodies[0], "files.example.com%2Fa.bin") {
		t.Fatalf("public address was not checked: %q %+v", c.bodies, j)
	}
}

func TestAuditVTConsentBoundToURL(t *testing.T) {
	a, j, c := vtAppC(t, "ask", "https://one.example.com/a.bin")
	j.VTChoice, j.VTBoundURL = "yes", "https://one.example.com/a.bin"
	j.URL = "https://two.example.com/other.bin"
	if !a.virusGate(t.Context(), j) || j.VTState != "choice-needed" || len(c.bodies) != 0 {
		t.Fatalf("consent for another address was reused: %+v %q", j, c.bodies)
	}
	// Wrong shown address is refused.
	if e := a.setVirusChoice(j.ID, "yes", "https://one.example.com/a.bin"); e == nil {
		t.Fatal("answer for a stale address accepted")
	}
	// A yes is spent by the submission: the next start asks again (also after restart).
	if e := a.setVirusChoice(j.ID, "yes", j.URL); e != nil {
		t.Fatal(e)
	}
	j.Running = true
	a.virusGate(t.Context(), j)
	if j.VTChoice != "checked" || j.VTBoundURL != j.URL || len(c.bodies) == 0 {
		t.Fatalf("%+v", j)
	}
	// Restart: the persisted checked result is bound to the address and is not resubmitted.
	c.bodies = nil
	raw, _ := json.Marshal(j)
	var back Job
	json.Unmarshal(raw, &back)
	if a.virusGate(t.Context(), &back) || len(c.bodies) != 0 {
		t.Fatal("restart resubmitted")
	}
	// Refresh of the address invalidates the result and the consent.
	back.URL = "https://three.example.com/a.bin"
	if !a.virusGate(t.Context(), &back) || back.VTState != "choice-needed" || len(c.bodies) != 0 {
		t.Fatalf("refresh kept consent: %+v", back)
	}
	// Unknown result spends the yes too.
	c.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) })
	back.VTChoice, back.VTBoundURL, back.Status = "yes", back.URL, "queued"
	a.virusGate(t.Context(), &back)
	if back.VTState != "unknown" || back.VTChoice != "" {
		t.Fatalf("unknown kept consent: %+v", back)
	}
}

func TestAuditVTRoutesRejectExtensionAndStaleWrites(t *testing.T) {
	a := testApp(t)
	a.state.VirusCheckMode = "always"
	do := func(route, origin, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/"+route, strings.NewReader(body))
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w
	}
	for _, c := range [][2]string{{"virus-mode", `{"VirusMode":"never"}`}, {"virus-key", `{"VirusKey":""}`}, {"virus-choice", `{"ID":"x","VirusChoice":"no","VirusShownURL":"u"}`}} {
		if w := do(c[0], "chrome-extension://abcdef", c[1]); w.Code != 403 {
			t.Fatal(c[0], "extension origin", w.Code)
		}
	}
	if w := do("virus-mode", "http://"+a.host, `{"VirusMode":"never"}`); w.Code != 409 || a.state.VirusCheckMode != "always" {
		t.Fatal("missing token accepted", w.Code)
	}
	if w := do("virus-mode", "http://"+a.host, `{"VirusMode":"never","ExpectedSettingsToken":"stale"}`); w.Code != 409 || a.state.VirusCheckMode != "always" {
		t.Fatal("stale token accepted", w.Code)
	}
	a.mu.Lock()
	tok := a.settingsTokens()["virus-mode"]
	a.mu.Unlock()
	if w := do("virus-mode", "http://"+a.host, `{"VirusMode":"never","ExpectedSettingsToken":"`+tok+`"}`); w.Code != 200 || a.state.VirusCheckMode != "never" {
		t.Fatal("valid token refused", w.Code)
	}
}

func TestAuditVTKeyFileAndStateStayTogether(t *testing.T) {
	a := testApp(t)
	a.vtTestBase = "http://127.0.0.1:1" // mock-only enable
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := a.saveVTKey(vtTestKey); e != nil {
		t.Fatal(e)
	}
	other := strings.Repeat("ab", 32)
	// Make the next save fail by pointing the data directory at a file.
	realDir := a.dir
	a.dir = filepath.Join(realDir, "state.json", "x")
	a.dir = realDir
	os.Chmod(realDir, 0500)
	defer os.Chmod(realDir, 0700)
	if os.Getuid() == 0 {
		t.Skip("permission-based failure not reproducible as root")
	}
	if e := a.saveVTKey(other); e == nil {
		t.Fatal("expected failure")
	}
	os.Chmod(realDir, 0700)
	if k, ok := a.loadVTKey(); !ok || k != vtTestKey || !a.state.VirusKeySet {
		t.Fatal("failed save changed the stored key or flag")
	}
	os.Chmod(realDir, 0500)
	if e := a.clearVTKey(); e == nil {
		t.Fatal("expected failure")
	}
	os.Chmod(realDir, 0700)
	if k, ok := a.loadVTKey(); !ok || k != vtTestKey || !a.state.VirusKeySet {
		t.Fatal("failed clear changed the key or flag")
	}
	if e := a.clearVTKey(); e != nil {
		t.Fatal(e)
	}
	if _, ok := a.loadVTKey(); ok {
		t.Fatal("key usable after clear")
	}
}

func TestAuditVTUsesDownloadProxyPolicy(t *testing.T) {
	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(502) }))
	defer proxy.Close()
	a := testApp(t)
	a.vtTestBase = "http://vt.invalid"
	res := a.checkVirusTotalURL(t.Context(), DownloadProxy{Mode: "manual", URL: proxy.URL}, vtTestKey, "https://files.example.com/a.bin")
	if hits.Load() == 0 || res.State != "unknown" {
		t.Fatalf("manual proxy was bypassed: hits=%d %+v", hits.Load(), res)
	}
}

func TestAuditVTKeyLeak(t *testing.T) {
	a, _, _ := vtAppC(t, "always", "https://x.example.com/a.bin")
	for _, rt := range []string{"state", "settings-defaults"} {
		r := httptest.NewRequest("GET", "http://"+a.host+"/"+a.token+"/"+rt, nil)
		r.Header.Set("X-Sail", "1")
		w := httptest.NewRecorder()
		a.handler(w, r)
		t.Logf("%s contains key=%v keySetFlag=%v", rt, strings.Contains(w.Body.String(), vtTestKey), strings.Contains(w.Body.String(), "VirusKeySet"))
	}
	jb, _ := json.Marshal(a.portableSettingsSnapshot())
	raw := string(jb)
	t.Logf("portable export contains key=%v mode=%v", strings.Contains(raw, vtTestKey), strings.Contains(raw, "Virus"))
}

func TestAuditVTPublicLookingNameThatResolvesPrivateIsNotSent(t *testing.T) {
	for _, ip := range []string{"10.1.2.3", "192.168.0.9", "127.0.0.1", "169.254.1.1", "::1", "fd00::1"} {
		a, j, c := vtAppC(t, "always", "https://cdn.example.com/a.bin")
		a.vtResolve = func(context.Context, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("93.184.216.34"), net.ParseIP(ip)}, nil
		}
		if !a.virusGate(t.Context(), j) || j.VTState != "not-checkable" || j.VTDetail != "private-address" || len(c.bodies) != 0 {
			t.Fatalf("%s: %+v %q", ip, j, c.bodies)
		}
	}
	a, j, c := vtAppC(t, "always", "https://cdn.example.com/a.bin")
	a.vtResolve = func(context.Context, string) ([]net.IP, error) { return nil, errors.New("nxdomain") }
	if !a.virusGate(t.Context(), j) || j.VTState != "not-checkable" || len(c.bodies) != 0 {
		t.Fatalf("unresolvable: %+v", j)
	}
}
