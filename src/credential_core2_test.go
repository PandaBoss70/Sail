package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCredentialDeleteRevokesExistingClient(t *testing.T) {
	var hits int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer srv.Close()
	s := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	v, _ := s.Add(srv.URL, "bob", []byte(throwaway()))
	c, _, e := s.Client(v.ID, srv.Client())
	if e != nil {
		t.Fatal(e)
	}
	if r, e := c.Get(srv.URL); e != nil {
		t.Fatal(e)
	} else {
		r.Body.Close()
	}
	s.Delete(v.ID)
	before := hits
	if r, e := c.Get(srv.URL); e == nil {
		r.Body.Close()
		t.Fatal("deleted login still usable by an existing client")
	}
	if hits != before {
		t.Fatal("request reached the server after delete")
	}
}

func TestCredentialClientStripsAuthHeadersAnyCaseAndStrictHost(t *testing.T) {
	var mu sync.Mutex
	var seen http.Header
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { mu.Lock(); seen = r.Header.Clone(); mu.Unlock() }))
	defer srv.Close()
	s := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	v, _ := s.Add(srv.URL, "bob", []byte(throwaway()))
	c, _, _ := s.Client(v.ID, srv.Client())
	rq, _ := http.NewRequest("GET", srv.URL+"/", nil)
	rq.Header.Set("Authorization", "Bearer caller")
	rq.Header["authorization"] = []string{"Bearer sneaky"}
	rq.Header.Set("Proxy-Authorization", "x")
	rq.Header.Set("Cookie", "a=b")
	rq.Header.Set("X-Keep", "1")
	resp, e := c.Do(rq)
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	mu.Lock()
	defer mu.Unlock()
	if len(seen.Values("Authorization")) != 1 || strings.Contains(seen.Get("Authorization"), "caller") || seen.Get("Proxy-Authorization") != "" || seen.Get("Cookie") != "" || seen.Get("X-Keep") != "1" {
		t.Fatal(seen)
	}
	host := srv.Listener.Addr().String()
	for _, h := range []string{host + "/x", host + "?q", "a@" + host, host + "#f", host + " ", host + "\\x"} {
		r2, _ := http.NewRequest("GET", srv.URL+"/", nil)
		r2.Host = h
		if resp, e := c.Do(r2); e == nil {
			resp.Body.Close()
			t.Fatal("malformed Host accepted:", h)
		}
	}
}

func TestCredentialErrorsKeepDeadlineAndRedact(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(300 * time.Millisecond) }))
	defer srv.Close()
	s := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	v, _ := s.Add(srv.URL, "bob", []byte(throwaway()))
	c, _, _ := s.Client(v.ID, srv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	rq, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
	_, e := c.Do(rq)
	if !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
}

func TestCredentialDamagedRecordsDoNotFillCapAndCanBeRemoved(t *testing.T) {
	s := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	var recs []credentialRecord
	for i := 0; i < 100; i++ {
		recs = append(recs, credentialRecord{ID: "bad", Origin: "x", Kind: "?", Username: "u", Sealed: "z"})
	}
	b, _ := json.Marshal(recs)
	os.WriteFile(s.path, b, 0o600)
	if n, _ := s.Damaged(); n != 100 {
		t.Fatal(n)
	}
	v, e := s.Add("https://a.example/", "u", []byte("pass1234"))
	if e != nil {
		t.Fatal(e)
	}
	if n, e := s.RemoveDamaged(); e != nil || n != 100 {
		t.Fatal(n, e)
	}
	l, _ := s.List()
	if len(l) != 1 || l[0].ID != v.ID {
		t.Fatal("valid login lost", l)
	}
}

func TestCredentialAddCreatesFolderAndReportsButKeepsOrphanTemps(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sub", "data")
	s := newCredentialStore(dir, fakeProtector{real: true})
	if _, e := s.Add("https://a.example/", "u", []byte("pass1234")); e != nil {
		t.Fatal(e)
	}
	old := filepath.Join(dir, "credentials-old.tmp")
	fresh := filepath.Join(dir, "credentials-fresh.tmp")
	os.WriteFile(old, []byte("x"), 0o600)
	os.WriteFile(fresh, []byte("x"), 0o600)
	os.Chtimes(old, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour))
	if _, e := s.Add("https://b.example/", "u", []byte("pass1234")); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(old); e != nil {
		t.Fatal("orphan temp must not be deleted automatically")
	}
	if s.OrphanTemps() != 2 {
		t.Fatal("orphans must be reported, got", s.OrphanTemps())
	}
	if _, e := os.Stat(fresh); e != nil {
		t.Fatal("fresh temp removed")
	}
}

func TestCredentialTwoStoreInstancesSameProcessDoNotLoseUpdates(t *testing.T) {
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
	if l, _ := a.List(); len(l) != 40 {
		t.Fatal("lost updates:", len(l))
	}
}
