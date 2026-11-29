package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGrabberTraversalDerivedDepthAndCandidateCap(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("User-agent: *\nAllow: /"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/docs/index.html" {
			w.Write([]byte(`<a href="child.html">child</a><img src="asset.png">`))
		} else {
			w.Write([]byte(`<a href="grandchild.html">deep</a><img src="other.png">`))
		}
	}))
	defer server.Close()
	scope := sailGrabberScope{Start: server.URL + "/docs/index.html", Origin: server.URL, Directory: "/docs/", Depth: 1, Pages: 10, Candidates: 10}
	b, _ := newGrabberBudget(11, 32<<20)
	s := &sailGrabberSession{scope: scope, client: &sailGuardedGrabberClient{client: server.Client()}, budget: b, pages: map[string]bool{}}
	result, e := s.discover(context.Background())
	if e != nil || result.Pages != 2 || len(result.Links) != 4 || len(paths) != 3 {
		t.Fatal(result, e, paths)
	}
}
func TestGrabberRobotsFailureLatched(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++; w.WriteHeader(404) }))
	defer server.Close()
	b, _ := newGrabberBudget(10, 10000)
	s := &sailGrabberSession{scope: sailGrabberScope{Origin: server.URL, Start: server.URL + "/"}, client: &sailGuardedGrabberClient{client: server.Client()}, budget: b, pages: map[string]bool{}}
	for i := 0; i < 3; i++ {
		if e := s.loadRobots(context.Background()); e == nil {
			t.Fatal("failure accepted")
		}
	}
	if hits != 1 || b.Requests != 9 {
		t.Fatal("robots retried", hits, b.Requests)
	}
}

func TestGrabberChildFailureReportsPartialFindings(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("User-agent: *\nAllow: /"))
			return
		}
		if r.URL.Path == "/missing.html" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<a href="missing.html">missing</a><a href="extensionless">unknown</a>`))
	}))
	defer server.Close()
	scope := sailGrabberScope{Start: server.URL + "/index.html", Origin: server.URL, Directory: "/", Depth: 1, Pages: 10, Candidates: 10}
	b, _ := newGrabberBudget(11, 32<<20)
	s := &sailGrabberSession{scope: scope, client: &sailGuardedGrabberClient{client: server.Client()}, budget: b, pages: map[string]bool{}}
	r, e := s.discover(context.Background())
	if e == nil || r.Status != "page-failed-partial" || !r.Stopped || len(r.Links) != 2 || r.Links[1].Kind != "unclassified-link" || hits != 3 {
		t.Fatal(r, e, hits)
	}
}
