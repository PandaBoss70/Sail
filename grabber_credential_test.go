package main

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestGrabberSessionSendsSavedLoginOnlyToPagesOfExactOrigin(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]string{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.Header.Get("Authorization")
		mu.Unlock()
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		if r.URL.Path == "/dir/redir" {
			http.Redirect(w, r, "http://127.0.0.1:1/leak", 302)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<html><a href=\"/dir/f.zip\">f</a></html>"))
	}))
	defer srv.Close()
	store := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	view, e := store.Add(srv.URL, "bob", []byte("s3cretPASS"))
	if e != nil {
		t.Fatal(e)
	}
	scope := sailGrabberScope{Start: srv.URL + "/dir/", Origin: srv.URL, Directory: "/dir/", Depth: 0, Pages: 5, Candidates: 10}
	s, e := newGrabberSession(scope)
	if e == nil {
		t.Skip("scope with a test port is expected to be refused by newGrabberSession")
	}
	b, _ := newGrabberBudget(6, 32<<20)
	s = &sailGrabberSession{scope: scope, client: &sailGuardedGrabberClient{client: srv.Client()}, budget: b, pages: map[string]bool{}}
	s.withPageClient()
	if e := s.useCredential(store, view.ID); e != nil {
		t.Fatal(e)
	}
	if e := s.loadRobots(context.Background()); e != nil {
		t.Fatal(e)
	}
	if _, e := s.page(context.Background(), srv.URL+"/dir/", 0); e != nil {
		t.Fatal(e)
	}
	mu.Lock()
	defer mu.Unlock()
	if seen["/robots.txt"] != "" {
		t.Fatal("robots.txt must not carry the saved login")
	}
	if !strings.HasPrefix(seen["/dir/"], "Basic ") {
		t.Fatal("page fetch must carry the saved login", seen)
	}
	if strings.Contains(seen["/dir/"], "s3cretPASS") {
		t.Fatal("secret must be encoded, not plain")
	}
}

func TestGrabberCredentialBindingAndOrigin(t *testing.T) {
	a := testApp(t)
	a.credentials = newCredentialStore(t.TempDir(), fakeProtector{real: true})
	v, e := a.credentials.Add("https://example.com", "bob", []byte("s3cretPASS"))
	if e != nil {
		t.Fatal(e)
	}
	ok, _ := newGrabberScope("https://example.com/dir/", 0, 50, 200)
	other, _ := newGrabberScope("https://other.example/dir/", 0, 50, 200)
	plain, _ := newGrabberScope("http://example.com/dir/", 0, 50, 200)
	if !a.grabberCredentialOK(ok, v.ID) {
		t.Fatal("exact https origin must match")
	}
	if a.grabberCredentialOK(other, v.ID) || a.grabberCredentialOK(plain, v.ID) || a.grabberCredentialOK(ok, "nope") {
		t.Fatal("other origin, http or unknown id must not match")
	}
	tok, e := a.grabber.prepare(ok, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	if !a.grabber.bindCredential(tok, v.ID, "bob @ https://example.com") || a.grabber.credentialFor(tok) != v.ID {
		t.Fatal("bind")
	}
	if a.grabber.credentialFor("wrong") != "" || a.grabber.bindCredential("wrong", v.ID, "x") {
		t.Fatal("wrong token must not read or bind")
	}
	tok2, _ := a.grabber.prepare(ok, time.Now())
	if a.grabber.credentialFor(tok2) != "" {
		t.Fatal("a new review must not inherit a saved login")
	}
}

func credEchoServer(t *testing.T, secretPathPart, b64 string) *httptest.Server {
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<html><a href=\"/dir/report.zip\">ok</a><a href=\"/dir/" + secretPathPart + ".zip\">leak1</a><a href=\"/dir/" + b64 + ".zip\">leak2</a><a href=\"/dir/Basic%20" + b64 + ".zip\">leak3</a><a href=\"/dir/notes.pdf\">ok2</a></html>"))
	}))
}

func TestAuthenticatedScanOmitsEchoedCredentialLinksAndKeepsLegitimateOnes(t *testing.T) {
	const pass = "s3cretPASS"
	b64 := base64.StdEncoding.EncodeToString([]byte("bob:" + pass))
	srv := credEchoServer(t, pass, strings.TrimRight(b64, "="))
	defer srv.Close()
	store := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	view, _ := store.Add(srv.URL, "bob", []byte(pass))
	scope := sailGrabberScope{Start: srv.URL + "/dir/", Origin: srv.URL, Directory: "/dir/", Depth: 0, Pages: 3, Candidates: 20}
	b, _ := newGrabberBudget(4, 32<<20)
	s := &sailGrabberSession{scope: scope, client: &sailGuardedGrabberClient{client: srv.Client()}, budget: b, pages: map[string]bool{}}
	s.withPageClient()
	if e := s.useCredential(store, view.ID); e != nil {
		t.Fatal(e)
	}
	res, e := s.discover(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if !res.Authenticated || res.OmittedCredentialLinks < 2 {
		t.Fatalf("authenticated=%v omitted=%d", res.Authenticated, res.OmittedCredentialLinks)
	}
	got := map[string]bool{}
	for _, l := range res.Links {
		got[l.URL] = true
		if strings.Contains(l.URL, pass) || strings.Contains(l.URL, b64) || strings.Contains(l.URL, strings.TrimRight(b64, "=")) {
			t.Fatal("credential form listed:", l.URL)
		}
	}
	if !got[srv.URL+"/dir/report.zip"] || !got[srv.URL+"/dir/notes.pdf"] {
		t.Fatal("legitimate links must be kept", got)
	}
	// The same page without a saved login keeps every link: this is not a content filter on guests.
	s2 := &sailGrabberSession{scope: scope, client: &sailGuardedGrabberClient{client: srv.Client()}, budget: b, pages: map[string]bool{}}
	b2, _ := newGrabberBudget(4, 32<<20)
	s2.budget = b2
	s2.withPageClient()
	r2, e := s2.discover(context.Background())
	if e != nil || r2.Authenticated || r2.OmittedCredentialLinks != 0 || len(r2.Links) < 5 {
		t.Fatal("guest scan must keep all links", e, r2.Authenticated, len(r2.Links))
	}
}

func TestSignedInScanCannotBeSnapshottedOrCompared(t *testing.T) {
	a := testApp(t)
	a.state.GrabberProjects = []GrabberProject{{ID: "p1", Name: "n", URL: "https://example.com/dir/", Depth: 0}}
	scope, _ := newGrabberScope("https://example.com/dir/", 0, 50, 200)
	tok, _ := a.grabber.prepare(scope, time.Now())
	a.grabber.mu.Lock()
	a.grabber.result = sailGrabberResult{Links: []sailGrabberLink{{URL: "https://example.com/dir/a.zip", Kind: "file"}}, Status: "finished-limited-scan", Authenticated: true}
	a.grabber.mu.Unlock()
	a.mu.Lock()
	_, e1 := a.saveGrabberSnapshot("p1", tok, time.Now())
	a.mu.Unlock()
	if e1 == nil || !strings.Contains(e1.Error(), "signed-in") {
		t.Fatal("signed-in scan must not be saved", e1)
	}
	a.mu.Lock()
	a.state.GrabberProjects[0].Snapshot = &GrabberSnapshot{SavedAt: 1, Complete: true, URLs: []string{"https://example.com/dir/a.zip"}}
	_, e2 := a.compareGrabberSnapshot("p1", tok, time.Now())
	a.mu.Unlock()
	if e2 == nil || !strings.Contains(e2.Error(), "signed-in") {
		t.Fatal("signed-in scan must not be compared", e2)
	}
}

func TestShortPasswordsAreRefusedForScans(t *testing.T) {
	a := testApp(t)
	a.credentials = newCredentialStore(t.TempDir(), fakeProtector{real: true})
	o := "http://" + a.host
	if w := credCall(a, `{"Action":"add","URL":"https://example.com","User":"bob","Secret":"abc"}`, o); w.Code != 400 || strings.Contains(w.Body.String(), "abc\"") {
		t.Fatal("short password must be refused at add", w.Code)
	}
	if w := credCall(a, `{"Action":"add","URL":"https://example.com","User":"bob","Secret":"abcd"}`, o); w.Code != 200 {
		t.Fatal("4 characters must be accepted", w.Code)
	}
	// A record saved by an older version with a short password stays unusable for scans.
	v, e := a.credentials.Add("https://short.example", "bob", []byte("ab"))
	if e != nil {
		t.Fatal(e)
	}
	if !a.grabberCredentialTooShort(v.ID) {
		t.Fatal("short stored password must be flagged")
	}
	scope := sailGrabberScope{Start: "https://short.example/", Origin: "https://short.example", Directory: "/", Pages: 1, Candidates: 1}
	b, _ := newGrabberBudget(2, 1<<20)
	s := &sailGrabberSession{scope: scope, client: &sailGuardedGrabberClient{client: &http.Client{}}, budget: b, pages: map[string]bool{}}
	if s.useCredential(a.credentials, v.ID) == nil {
		t.Fatal("a scan must refuse a short stored password")
	}
}
