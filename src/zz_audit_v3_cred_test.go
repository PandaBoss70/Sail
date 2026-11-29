package main

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type v3srv struct {
	srv  *httptest.Server
	mu   sync.Mutex
	auth []string
	n    int
}

func newV3(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) *v3srv {
	s := &v3srv{}
	s.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.n++
		s.auth = append(s.auth, r.Header.Values("Authorization")...)
		s.mu.Unlock()
		if h != nil {
			h(w, r)
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func v3client(t *testing.T, st *credentialStore, id string, s *v3srv) (*http.Client, func(string) string) {
	c, red, e := st.Client(id, s.srv.Client())
	if e != nil {
		t.Fatal(e)
	}
	return c, red
}

func TestAuditV3ClientSendsOnlyToExactOriginAndNeverFollows(t *testing.T) {
	var other *v3srv = newV3(t, nil)
	a := newV3(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cross":
			http.Redirect(w, r, other.srv.URL+"/x", 302)
		case "/same":
			http.Redirect(w, r, "/ok", 302)
		}
	})
	st := credStore(t)
	sec := throwaway()
	v, e := st.Add(a.srv.URL, "bob", []byte(sec))
	if e != nil {
		t.Fatal(e)
	}
	c, _ := v3client(t, st, v.ID, a)
	for _, p := range []string{"/cross", "/same"} {
		r, e := c.Get(a.srv.URL + p)
		if e != nil || r.StatusCode != 302 {
			t.Fatal(p, e)
		}
		r.Body.Close()
	}
	if other.n != 0 {
		t.Fatal("redirect followed to other origin")
	}
	// request to a different origin is refused before the network
	if _, e := c.Get(other.srv.URL + "/"); e == nil || other.n != 0 {
		t.Fatal("sent to another origin", e)
	}
	// Host header override, query/escape tricks
	for _, h := range []string{"evil.test", "127.0.0.1", a.srv.Listener.Addr().String() + "/x", a.srv.Listener.Addr().String() + "?q", "a@" + a.srv.Listener.Addr().String()} {
		rq, _ := http.NewRequest("GET", a.srv.URL+"/", nil)
		rq.Host = h
		before := a.n
		resp, e := c.Do(rq)
		if e == nil {
			resp.Body.Close()
			if a.n != before {
				t.Errorf("request with Host %q reached server with credentials", h)
			}
		}
	}
	// caller-set Authorization is replaced; non-canonical duplicate key behaviour
	rq, _ := http.NewRequest("GET", a.srv.URL+"/", nil)
	rq.Header.Set("Authorization", "Bearer caller")
	rq.Header["authorization"] = []string{"Bearer sneaky"}
	a.mu.Lock()
	a.auth = nil
	a.mu.Unlock()
	if resp, e := c.Do(rq); e == nil {
		resp.Body.Close()
	}
	a.mu.Lock()
	got := append([]string(nil), a.auth...)
	a.mu.Unlock()
	for _, g := range got {
		if strings.Contains(g, "caller") || strings.Contains(g, "sneaky") {
			t.Errorf("caller Authorization survived: %v", got)
		}
	}
	if len(got) != 1 {
		t.Logf("server saw %d Authorization values: %v", len(got), got)
	}
}

func TestAuditV3ClientRequiresGuardedTransportOnlyByNilCheck(t *testing.T) {
	st := credStore(t)
	v, _ := st.Add("https://a.example/", "u", []byte("pass1234"))
	if _, _, e := st.Client(v.ID, &http.Client{Transport: http.DefaultTransport}); e == nil {
		t.Log("NOTE: Client accepts http.DefaultTransport (any non-nil transport); 'guarded' is the caller's responsibility, not checked")
	}
	if _, _, e := st.Client(v.ID, &http.Client{}); e == nil {
		t.Error("nil transport accepted")
	}
	if _, _, e := st.Client(v.ID, nil); e == nil {
		t.Error("nil client accepted")
	}
}

func TestAuditV3ErrorsKeepCancelAndTimeoutKinds(t *testing.T) {
	a := newV3(t, func(w http.ResponseWriter, r *http.Request) { time.Sleep(300 * time.Millisecond) })
	st := credStore(t)
	v, _ := st.Add(a.srv.URL, "bob", []byte(throwaway()))
	c, _ := v3client(t, st, v.ID, a)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	rq, _ := http.NewRequestWithContext(ctx, "GET", a.srv.URL, nil)
	_, e := c.Do(rq)
	if e == nil {
		t.Fatal("no error")
	}
	if !errors.Is(e, context.DeadlineExceeded) {
		t.Errorf("DEFECT (low): deadline error type lost by errors.New(redact(...)): %v", e)
	}
}

func TestAuditV3ResponseBodyAndHeadersNotRedacted(t *testing.T) {
	sec := throwaway()
	a := newV3(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "echo "+r.Header.Get("Authorization")) })
	st := credStore(t)
	v, _ := st.Add(a.srv.URL, "bob", []byte(sec))
	c, red := v3client(t, st, v.ID, a)
	r, _ := c.Get(a.srv.URL)
	b, _ := io.ReadAll(r.Body)
	if strings.Contains(string(b), base64.StdEncoding.EncodeToString([]byte("bob:"+sec))) {
		t.Log("NOTE: response body returned to the caller carries the echoed header; callers must run it through the redactor before any log or UI (redactor does remove it):", !strings.Contains(red(string(b)), sec))
	}
}

func TestAuditV3RedactorResidualForms(t *testing.T) {
	st := credStore(t)
	sec := "p<a>&'\"x y+z"
	v, _ := st.Add("https://a.example/", "bob", []byte(sec))
	r, _ := http.NewRequest("GET", "https://a.example/", nil)
	_ = r
	cl, red, e := st.Client(v.ID, &http.Client{Transport: http.DefaultTransport})
	if e != nil || cl == nil {
		t.Fatal(e)
	}
	forms := map[string]string{
		"html-escaped": strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "'", "&#39;", "\"", "&#34;").Replace(sec),
		"form-plus":    strings.ReplaceAll(sec, " ", "+"),
		"hex":          "70", // placeholder, ignored
	}
	for n, f := range forms {
		if f == "70" || f == sec {
			continue
		}
		if strings.Contains(red("e "+f), f) {
			t.Logf("redactor leaves %s form: %q", n, f)
			t.Fail()
		}
	}
	// short secrets
	v2, _ := st.Add("https://b.example/", "bob", []byte("abc"))
	_, red2, _ := st.Client(v2.ID, &http.Client{Transport: http.DefaultTransport})
	if strings.Contains(red2("password abc rejected"), "abc") {
		t.Log("LIMIT (documented): 3-char secret in free text is not redacted")
	}
}

func TestAuditV3PersistenceAndFile(t *testing.T) {
	// missing directory
	st := newCredentialStore(filepath.Join(t.TempDir(), "nodir"), fakeProtector{real: true})
	if _, e := st.Add("https://a.example/", "u", []byte("pass1234")); e != nil {
		t.Logf("NOTE: Add fails if the data dir does not exist (no MkdirAll): %v", e)
	}
	// stale temp does not block; leftovers are never cleaned
	st = credStore(t)
	os.WriteFile(st.path+".tmp", []byte("x"), 0o600)
	os.WriteFile(filepath.Join(filepath.Dir(st.path), "credentials-111.tmp"), []byte("old sealed data"), 0o600)
	if _, e := st.Add("https://a.example/", "u", []byte("pass1234")); e != nil {
		t.Errorf("stale temp blocks save: %v", e)
	}
	if _, e := os.Stat(filepath.Join(filepath.Dir(st.path), "credentials-111.tmp")); e == nil {
		t.Log("NOTE: orphaned credentials-*.tmp from an earlier crash is never removed (it may hold sealed blobs of since-deleted logins)")
	}
	// oversize / non-regular file
	os.WriteFile(st.path, make([]byte, credentialFileLimit+1), 0o600)
	if _, e := st.List(); e == nil {
		t.Error("oversize accepted")
	}
	os.Remove(st.path)
	os.Mkdir(st.path, 0o700)
	if _, e := st.List(); e == nil {
		t.Error("directory accepted")
	}
}

func TestAuditV3HiddenInvalidRecordsCountTowardCapAndCannotBeListed(t *testing.T) {
	st := credStore(t)
	var recs []credentialRecord
	for i := 0; i < 100; i++ {
		recs = append(recs, credentialRecord{ID: "bad" + string(rune('a'+i%26)), Origin: "x", Kind: "?", Username: "u", Sealed: "z"})
	}
	b, _ := json.Marshal(recs)
	os.WriteFile(st.path, b, 0o600)
	l, _ := st.List()
	_, e := st.Add("https://a.example/", "u", []byte("pass1234"))
	if len(l) == 0 && e != nil {
		t.Errorf("DEFECT (low): 100 invisible invalid records fill the cap, List shows none, and Add is refused (%v); nothing in the API can remove them", e)
	}
}

func TestAuditV3TwoStoresSameFileLoseUpdates(t *testing.T) {
	dir := t.TempDir()
	a := newCredentialStore(dir, fakeProtector{real: true})
	b := newCredentialStore(dir, fakeProtector{real: true})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			a.Add("https://a"+string(rune('a'+i))+".example/", "u", []byte("pass1234"))
		}(i)
		go func(i int) {
			defer wg.Done()
			b.Add("https://b"+string(rune('a'+i))+".example/", "u", []byte("pass1234"))
		}(i)
	}
	wg.Wait()
	l, _ := a.List()
	if len(l) != 40 {
		t.Logf("LIMIT: two store instances on one file (two Sail processes) kept %d of 40 saves; no file lock, mutex is per instance", len(l))
	}
}

func TestAuditV3DeleteDoesNotRevokeLiveClient(t *testing.T) {
	a := newV3(t, nil)
	st := credStore(t)
	v, _ := st.Add(a.srv.URL, "bob", []byte(throwaway()))
	c, _ := v3client(t, st, v.ID, a)
	st.Delete(v.ID)
	if r, e := c.Get(a.srv.URL); e == nil {
		r.Body.Close()
		t.Log("NOTE: a client built before Delete keeps sending the secret")
	}
}

func TestAuditV3OriginEdges(t *testing.T) {
	cases := map[string]bool{ // want accepted?
		"https://example.com":      true,
		"https://example.com.":     true,
		"https://example.com..":    false,
		"https://.":                false,
		"https://[::1]":            true,
		"https://[fe80::1%25eth0]": false,
		"https://[::1]:0":          false,
		"https://a:65536":          false,
		"https://a:+443":           false,
		"https://a\\@b/":           false,
		"https://a b/":             false,
		"https://a.example/%2f":    true,
		"https://127.1":            true,
	}
	for in, want := range cases {
		o, e := credentialOrigin(in)
		if (e == nil) != want {
			t.Errorf("%q -> %q %v (want accepted=%v)", in, o, e, want)
		}
	}
	a, _ := credentialOrigin("https://[::1]:443/")
	b, _ := credentialOrigin("https://[::1]/")
	if a != b {
		t.Error("default port not canonical for IPv6")
	}
	_ = url.Parse
	_ = tls.VersionTLS12
}
