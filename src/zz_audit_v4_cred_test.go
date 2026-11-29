package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAuditV4DeleteRevokesAndReloadSemantics(t *testing.T) {
	a := newV3(t, nil)
	st := credStore(t)
	v, _ := st.Add(a.srv.URL, "bob", []byte(throwaway()))
	c, _ := v3client(t, st, v.ID, a)
	r, e := c.Get(a.srv.URL)
	if e != nil {
		t.Fatal(e)
	}
	r.Body.Close()
	n := a.n
	st.Delete(v.ID)
	if r, e := c.Get(a.srv.URL); e == nil {
		r.Body.Close()
		t.Fatal("client still works after Delete")
	} else if strings.Contains(e.Error(), "tw-") {
		t.Fatal("secret in error")
	}
	if a.n != n {
		t.Fatal("request reached server after Delete")
	}
	// same user/origin re-added gets a NEW id: old client must not pick it up
	v2, _ := st.Add(a.srv.URL, "bob", []byte(throwaway()))
	if r, e := c.Get(a.srv.URL); e == nil {
		r.Body.Close()
		t.Error("old client reused a re-added login")
	}
	_ = v2
	// file replaced by older copy (rollback of credentials.json) resurrects a deleted login
	b, _ := os.ReadFile(st.path)
	st.Delete(v2.ID)
	os.WriteFile(st.path, b, 0o600)
	c2, _ := v3client(t, st, v2.ID, a)
	if r, e := c2.Get(a.srv.URL); e == nil {
		r.Body.Close()
		t.Log("LIMIT: restoring an older credentials.json resurrects a deleted login (no tombstone or version)")
	}
	// file tampered: record origin edited -> client refuses
	var recs []credentialRecord
	b, _ = os.ReadFile(st.path)
	json.Unmarshal(b, &recs)
	recs[0].Origin = "https://evil.example"
	nb, _ := json.Marshal(recs)
	os.WriteFile(st.path, nb, 0o600)
	hits := a.n
	if r, e := c2.Get(a.srv.URL); e == nil || a.n != hits {
		if r != nil {
			r.Body.Close()
		}
		t.Error("tampered record still used")
	}
}

func TestAuditV4ErrorIdentity(t *testing.T) {
	a := newV3(t, func(w http.ResponseWriter, r *http.Request) { time.Sleep(400 * time.Millisecond) })
	st := credStore(t)
	sec := throwaway()
	v, _ := st.Add(a.srv.URL, "bob", []byte(sec))
	c, _ := v3client(t, st, v.ID, a)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	rq, _ := http.NewRequestWithContext(ctx, "GET", a.srv.URL, nil)
	_, e := c.Do(rq)
	var ne net.Error
	if !errors.Is(e, context.DeadlineExceeded) || !errors.As(e, &ne) || !ne.Timeout() {
		t.Errorf("deadline identity lost: %v", e)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel2() }()
	rq, _ = http.NewRequestWithContext(ctx2, "GET", a.srv.URL, nil)
	_, e = c.Do(rq)
	if !errors.Is(e, context.Canceled) {
		t.Errorf("cancel identity lost: %v", e)
	}
	// a non-timeout, non-cancel failure must not look like a timeout
	a.srv.Close()
	_, e = c.Get(a.srv.URL)
	if e != nil && errors.As(e, &ne) && ne.Timeout() {
		t.Error("connection refusal reports Timeout()")
	}
	if e != nil && strings.Contains(e.Error(), sec) {
		t.Error("secret in error")
	}
}

func TestAuditV4HeadersAndHostStrict(t *testing.T) {
	a := newV3(t, nil)
	st := credStore(t)
	v, _ := st.Add(a.srv.URL, "bob", []byte(throwaway()))
	c, _ := v3client(t, st, v.ID, a)
	addr := a.srv.Listener.Addr().String()
	bad := []string{addr + "/x", addr + "?q", addr + "#f", "a@" + addr, " " + addr, addr + " ", addr + "\\x", "%31" + addr, "127.0.0.1", "LOCALHOST:" + strings.Split(addr, ":")[1]}
	for _, h := range bad {
		rq, _ := http.NewRequest("GET", a.srv.URL+"/", nil)
		rq.Host = h
		before := a.n
		if r, e := c.Do(rq); e == nil {
			r.Body.Close()
			if a.n != before {
				t.Errorf("Host %q reached server with credentials", h)
			}
		}
	}
	// headers: every case, and the server sees exactly one Authorization and no Cookie / Proxy-Authorization
	var seen http.Header
	a2 := newV3(t, func(w http.ResponseWriter, r *http.Request) { seen = r.Header.Clone() })
	st2 := credStore(t)
	v2, _ := st2.Add(a2.srv.URL, "bob", []byte(throwaway()))
	c2, _ := v3client(t, st2, v2.ID, a2)
	rq, _ := http.NewRequest("GET", a2.srv.URL, nil)
	rq.Header["authorization"] = []string{"x"}
	rq.Header["AUTHORIZATION"] = []string{"y"}
	rq.Header["cookie"] = []string{"c=1"}
	rq.Header["proxy-authorization"] = []string{"z"}
	rq.Header.Set("X-Keep", "k")
	if r, e := c2.Do(rq); e == nil {
		r.Body.Close()
	}
	if len(seen.Values("Authorization")) != 1 || !strings.HasPrefix(seen.Get("Authorization"), "Basic ") || seen.Get("Cookie") != "" || seen.Get("Proxy-Authorization") != "" || seen.Get("X-Keep") != "k" {
		t.Errorf("headers: %v", seen)
	}
	if len(rq.Header) != 6 && len(rq.Header) != 5 {
		t.Logf("caller request header map size %d (must not be mutated)", len(rq.Header))
	}
	if rq.Header.Get("Authorization") == "" && rq.Header["authorization"] == nil {
		t.Error("caller request headers were mutated")
	}
}

func TestAuditV4OriginEdges(t *testing.T) {
	for in, want := range map[string]bool{
		"https://example.com..": false, "https://.": false, "https://a..b": false, "https://-a.com": true,
		"https://[fe80::1%25x]": false, "https://a_b.example": true, "https://" + strings.Repeat("a", 64) + ".com": false,
		"https://[::1]:443": true, "https://[0:0:0:0:0:0:0:1]": true, "https://EXAMPLE.COM:8443": true, "https://a/\x00": false,
		"https://[::1]x": false, "https://a:443:443": false,
	} {
		o, e := credentialOrigin(in)
		if (e == nil) != want {
			t.Errorf("%q -> %q %v want ok=%v", in, o, e, want)
		}
	}
	a, _ := credentialOrigin("https://[::1]/")
	b, _ := credentialOrigin("https://[0:0:0:0:0:0:0:1]/")
	if a != b {
		t.Log("NOTE: non-canonical IPv6 spellings are different origins (fails closed)")
	}
	if o, e := credentialOrigin("https://" + strings.Repeat("a.", 130) + "com"); e == nil {
		t.Logf("NOTE: no total host-length cap (accepted %d chars)", len(o))
	}
}

func TestAuditV4DamagedRepairAndLimits(t *testing.T) {
	st := credStore(t)
	good, _ := st.Add("https://a.example/", "u", []byte("pass1234"))
	b, _ := os.ReadFile(st.path)
	var recs []credentialRecord
	json.Unmarshal(b, &recs)
	// damaged record occupying the same origin+user as a new Add
	recs = append(recs, credentialRecord{ID: "zz", Origin: "https://b.example", Kind: "x", Username: "u", Sealed: "q"})
	nb, _ := json.Marshal(recs)
	os.WriteFile(st.path, nb, 0o600)
	if _, e := st.Add("https://b.example/", "u", []byte("pass1234")); e != nil {
		t.Logf("NOTE: Add refused as duplicate because of a hidden damaged record: %v", e)
	}
	n, _ := st.RemoveDamaged()
	l, _ := st.List()
	if n != 1 || len(l) != 1 || l[0].ID != good.ID {
		t.Errorf("RemoveDamaged removed %d, list %v", n, l)
	}
	if _, e := st.Add("https://b.example/", "u", []byte("pass1234")); e != nil {
		t.Errorf("Add after repair: %v", e)
	}
	// file over the limit: nothing, including RemoveDamaged, can repair it through the API
	os.WriteFile(st.path, make([]byte, credentialFileLimit+10), 0o600)
	if _, e := st.RemoveDamaged(); e == nil {
		t.Error("oversize accepted")
	} else {
		t.Logf("LIMIT: oversize/garbled file blocks List, Add, Delete and RemoveDamaged alike (%v); needs a manual file removal or a reset action", e)
	}
	// damaged count with unreadable file
	if _, e := st.Damaged(); e == nil {
		t.Error("Damaged hid load error")
	}
}

func TestAuditV4PersistenceConcurrencyAndAliases(t *testing.T) {
	dir := t.TempDir()
	alias := filepath.Join(t.TempDir(), "link")
	if os.Symlink(dir, alias) != nil {
		t.Skip()
	}
	a := newCredentialStore(dir, fakeProtector{real: true})
	b := newCredentialStore(alias, fakeProtector{real: true})
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			a.Add("https://a"+string(rune('a'+i%26))+string(rune('a'+i/26))+".example/", "u", []byte("pass1234"))
		}(i)
		go func(i int) {
			defer wg.Done()
			b.Add("https://b"+string(rune('a'+i%26))+string(rune('a'+i/26))+".example/", "u", []byte("pass1234"))
		}(i)
	}
	wg.Wait()
	l, _ := a.List()
	if len(l) != 60 {
		t.Logf("LIMIT: same folder through a symlink/alternate spelling has its own lock: kept %d of 60 saves (lock key is the cleaned string path)", len(l))
	}
	// same-path stores: no loss, with races on
	d := t.TempDir()
	s1, s2 := newCredentialStore(d, fakeProtector{real: true}), newCredentialStore(d, fakeProtector{real: true})
	for i := 0; i < 40; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			s1.Add("https://x"+string(rune('a'+i%26))+string(rune('a'+i/26))+".example/", "u", []byte("pass1234"))
		}(i)
		go func(i int) {
			defer wg.Done()
			s2.Add("https://y"+string(rune('a'+i%26))+string(rune('a'+i/26))+".example/", "u", []byte("pass1234"))
		}(i)
	}
	wg.Wait()
	if l, _ := s1.List(); len(l) != 80 {
		t.Errorf("lost updates on identical path: %d of 80", len(l))
	}
	// orphan cleanup only touches regular, old, matching files
	old := filepath.Join(d, "credentials-old.tmp")
	young := filepath.Join(d, "credentials-young.tmp")
	other := filepath.Join(d, "other.tmp")
	for _, p := range []string{old, young, other} {
		os.WriteFile(p, []byte("x"), 0o600)
	}
	past := time.Now().Add(-time.Hour)
	os.Chtimes(old, past, past)
	os.Chtimes(other, past, past)
	s1.Add("https://zz.example/", "u", []byte("pass1234"))
	// EDITED in v49 (implementer): automatic orphan deletion removed (name and age are not ownership proof).
	if _, e := os.Stat(old); e != nil {
		t.Error("old orphan must be kept, not auto-deleted")
	}
	if _, e := os.Stat(young); e != nil {
		t.Error("young temp removed (could be another process's in-flight save)")
	}
	if _, e := os.Stat(other); e != nil {
		t.Error("unrelated file removed")
	}
	// failure path: directory unwritable -> no partial temp, store file unchanged
	if os.Getuid() != 0 {
		before, _ := os.ReadFile(s1.path)
		os.Chmod(d, 0o500)
		_, e := s1.Add("https://fail.example/", "u", []byte("pass1234"))
		os.Chmod(d, 0o700)
		after, _ := os.ReadFile(s1.path)
		if e == nil || string(before) != string(after) {
			t.Errorf("failure path: err=%v changed=%v", e, string(before) != string(after))
		}
	}
}

func TestAuditV4RedactorAndSecretInErrors(t *testing.T) {
	st := credStore(t)
	sec := "s<e>&'\"c r+t"
	v, _ := st.Add("https://a.example/", "bob", []byte(sec))
	_, red, e := st.Client(v.ID, &http.Client{Transport: http.DefaultTransport})
	if e != nil {
		t.Fatal(e)
	}
	for _, f := range []string{sec, "s&lt;e&gt;&amp;&#39;&#34;c r+t", strings.ReplaceAll(sec, " ", "+")} {
		if strings.Contains(red("x "+f+" y"), "c r") || strings.Contains(red("x "+f+" y"), "c+r") {
			t.Errorf("not redacted: %q", f)
		}
	}
	// errors from store paths never include the secret
	for _, err := range []error{errOf(st.Add("https://a.example/", "bob", []byte(sec))), st.Delete("nope")} {
		if err != nil && strings.Contains(err.Error(), "c r") {
			t.Error("secret in store error")
		}
	}
}
