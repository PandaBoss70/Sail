package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func v8session(t *testing.T, srv *httptest.Server, store *credentialStore, id string) *sailGrabberSession {
	scope := sailGrabberScope{Start: srv.URL + "/dir/", Origin: srv.URL, Directory: "/dir/", Depth: 1, Pages: 5, Candidates: 10}
	b, _ := newGrabberBudget(6, 32<<20)
	s := &sailGrabberSession{scope: scope, client: &sailGuardedGrabberClient{client: srv.Client()}, budget: b, pages: map[string]bool{}}
	s.withPageClient()
	if id != "" {
		if e := s.useCredential(store, id); e != nil {
			t.Fatal(e)
		}
	}
	return s
}

// Redirect: no follow, secret not sent to the target, error generic; echo body does not reach error text.
func TestAuditV8RedirectAndEchoNoLeak(t *testing.T) {
	var mu sync.Mutex
	var target []string
	tgt := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		target = append(target, r.Header.Get("Authorization"))
		mu.Unlock()
	}))
	defer tgt.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("User-agent: *\nAllow: /\n"))
		case "/dir/redir.html":
			http.Redirect(w, r, tgt.URL+"/x", 302)
		case "/dir/401.html":
			w.Header().Set("WWW-Authenticate", `Basic realm="s3cretPASS"`)
			w.WriteHeader(401)
			w.Write([]byte("bad s3cretPASS " + r.Header.Get("Authorization")))
		default:
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html>" + r.Header.Get("Authorization") + "</html>"))
		}
	}))
	defer srv.Close()
	store := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	v, _ := store.Add(srv.URL, "bob", []byte("s3cretPASS"))
	s := v8session(t, srv, store, v.ID)
	if e := s.loadRobots(context.Background()); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{"redir.html", "401.html"} {
		_, e := s.page(context.Background(), srv.URL+"/dir/"+p, 0)
		if e == nil {
			t.Fatal(p, "must fail")
		}
		if strings.Contains(e.Error(), "s3cretPASS") || strings.Contains(e.Error(), "Basic ") {
			t.Fatal("error leaks", e.Error())
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(target) != 0 {
		t.Fatal("redirect was followed", target)
	}
	// Different-port origin must be refused by useCredential's store.Client guard at transport level.
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		target = append(target, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("x"))
	}))
	defer other.Close()
	_, e := s.client.client, error(nil)
	_ = e
	if _, e := s.pageClient.client.Get(other.URL + "/dir/a.html"); e == nil && len(target) > 0 {
		t.Fatal("credentialed client sent secret to another origin", target)
	}
}

// Echo: a page that echoes the Authorization header is passed through as page body (server already knows it);
// confirm what the session returns so the finding is documented.
func TestAuditV8EchoBodyReachesFindingsDocumented(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html><a href=\"/dir/" + r.Header.Get("Authorization") + ".zip\">x</a></html>"))
	}))
	defer srv.Close()
	store := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	v, _ := store.Add(srv.URL, "bob", []byte("s3cretPASS"))
	s := v8session(t, srv, store, v.ID)
	s.loadRobots(context.Background())
	body, e := s.page(context.Background(), srv.URL+"/dir/", 0)
	t.Log("err", e, "body has encoded header:", strings.Contains(string(body), "Basic "))
}

func v8prep(t *testing.T, a *App, url, cred string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(map[string]interface{}{"Action": "prepare", "URL": url, "Depth": 0, "Pages": 5, "Candidates": 10, "Credential": cred})
	return v5call(a, "/abc/grabber", a.host, string(b), map[string]string{"X-Sail": "1", "Origin": "http://" + a.host})
}

func TestAuditV8APIBindingAndDeletion(t *testing.T) {
	a, _, h := v5app(t)
	_ = h
	v, _ := a.credentials.Add("https://example.com", "bob", []byte("s3cretPASS"))
	for _, c := range []struct{ url, id string }{{"https://other.example/dir/", v.ID}, {"http://example.com/dir/", v.ID}, {"https://example.com/dir/", "bogus"}, {"https://example.com:443/dir/", v.ID}} {
		w := v8prep(t, a, c.url, c.id)
		t.Log(c.url, c.id, w.Code, strings.TrimSpace(w.Body.String()))
		if w.Code == 200 && c.id == "bogus" {
			t.Fatal("bogus id accepted")
		}
		if strings.Contains(w.Body.String(), "s3cretPASS") {
			t.Fatal("leak")
		}
	}
	w := v8prep(t, a, "https://example.com/dir/", v.ID)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"UsesSavedLogin":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	var o struct{ Token string }
	json.Unmarshal(w.Body.Bytes(), &o)
	if a.grabber.credentialFor(o.Token) == "" {
		t.Fatal("not bound")
	}
	// delete login, then run: must fail closed, no network.
	if e := a.credentials.Delete(v.ID); e != nil {
		t.Fatal(e)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		b, _ := json.Marshal(map[string]string{"Action": "run", "Token": o.Token})
		done <- v5call(a, "/abc/grabber", a.host, string(b), map[string]string{"X-Sail": "1", "Origin": "http://" + a.host})
	}()
	select {
	case r := <-done:
		t.Log("run after delete:", r.Code, strings.TrimSpace(r.Body.String()))
		if r.Code == 200 {
			t.Fatal("run succeeded after login deleted")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run hung (lock?)")
	}
	// status must show failure and no secret
	b, _ := json.Marshal(map[string]string{"Action": "status", "Token": o.Token})
	r := v5call(a, "/abc/grabber", a.host, string(b), map[string]string{"X-Sail": "1", "Origin": "http://" + a.host})
	t.Log("status", r.Code, r.Body.String())
	// token stale after reprepare
	w2 := v8prep(t, a, "https://example.com/dir/", "")
	var o2 struct{ Token string }
	json.Unmarshal(w2.Body.Bytes(), &o2)
	if a.grabber.credentialFor(o2.Token) != "" || strings.Contains(w2.Body.String(), `"UsesSavedLogin":true`) {
		t.Fatal("guest review shows login")
	}
}

// Deadlock probe: concurrent credential API and grabber prepare.
func TestAuditV8NoLockInversion(t *testing.T) {
	a, _, _ := v5app(t)
	v, _ := a.credentials.Add("https://example.com", "bob", []byte("s3cretPASS"))
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); v8prep(t, a, "https://example.com/dir/", v.ID) }()
		go func() {
			defer wg.Done()
			v5call(a, "/abc/credentials", a.host, `{"Action":"list"}`, map[string]string{"X-Sail": "1", "Origin": "http://" + a.host})
		}()
	}
	ch := make(chan struct{})
	go func() { wg.Wait(); close(ch) }()
	select {
	case <-ch:
	case <-time.After(15 * time.Second):
		t.Fatal("deadlock")
	}
}
