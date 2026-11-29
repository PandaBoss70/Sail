package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGrabberSessionRobotsMandatoryAndScopeLimits(t *testing.T) {
	var visits []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visits = append(visits, r.URL.Path)
		if r.UserAgent() != "SailGrabber/1.0" {
			t.Error("crawler identity missing")
		}
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("User-agent: *\nDisallow: /docs/private\n"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<a href='file.zip'>file</a>"))
	}))
	defer server.Close()
	scope := sailGrabberScope{Start: server.URL + "/docs/index.html", Origin: server.URL, Directory: "/docs/", Depth: 0, Pages: 2, Candidates: 10}
	b, _ := newGrabberBudget(3, 32<<20)
	s := &sailGrabberSession{scope: scope, budget: b, pages: map[string]bool{}}
	var e error
	defer s.close()
	s.client = &sailGuardedGrabberClient{client: server.Client()} // Fixture-only bypass, constructor remains guarded.
	if _, e = s.page(context.Background(), scope.Start, 0); e == nil || len(visits) != 0 {
		t.Fatal("page before robots")
	}
	if e = s.loadRobots(context.Background()); e != nil {
		t.Fatal(e)
	}
	if _, e = s.page(context.Background(), scope.Start, 1); e == nil {
		t.Fatal("depth ignored")
	}
	if _, e = s.page(context.Background(), scope.Origin+"/docs/private", 0); e == nil {
		t.Fatal("robots ignored")
	}
	if _, e = s.page(context.Background(), scope.Start, 0); e != nil {
		t.Fatal(e)
	}
	if _, e = s.page(context.Background(), scope.Start, 0); e == nil {
		t.Fatal("duplicate fetched")
	}
	if len(visits) != 2 || visits[0] != "/robots.txt" {
		t.Fatal(visits)
	}
}
