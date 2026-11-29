package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGrabberMetadataBudgetLimitsAndRedirect(t *testing.T) {
	hits := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.Header.Get("Accept-Encoding") != "identity" || r.Header.Get("Cookie") != "" {
			t.Error("unsafe headers")
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/target", 302)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(strings.Repeat("x", 20)))
	}))
	defer s.Close()
	b, _ := newGrabberBudget(2, 100)
	if body, e := fetchGrabberMetadata(context.Background(), &sailGuardedGrabberClient{client: s.Client()}, s.URL, "Captured/1", "html", b); e != nil || len(body) != 20 || b.Bytes != 80 || b.Requests != 1 {
		t.Fatal(len(body), e, b)
	}
	if _, e := fetchGrabberMetadata(context.Background(), &sailGuardedGrabberClient{client: s.Client()}, s.URL+"/redirect", "", "html", b); e == nil || hits != 2 || b.Requests != 0 {
		t.Fatal("redirect followed/refund", e, hits)
	}
	if _, e := fetchGrabberMetadata(context.Background(), &sailGuardedGrabberClient{client: s.Client()}, s.URL, "", "html", b); e == nil || hits != 2 {
		t.Fatal("exhausted budget requested")
	}
}
func TestGrabberMetadataOversizeFailClosed(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.(http.Flusher).Flush()
		w.Write([]byte(strings.Repeat("x", 30)))
	}))
	defer s.Close()
	b, _ := newGrabberBudget(1, 10)
	if _, e := fetchGrabberMetadata(context.Background(), &sailGuardedGrabberClient{client: s.Client()}, s.URL, "", "html", b); e == nil || b.Bytes != 0 {
		t.Fatal("overflow accepted", e, b.Bytes)
	}
}

func TestGrabberExactKnownBudgetAndIdentityEncoding(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Encoding", "identity")
		w.Header().Set("Content-Length", "5")
		w.Write([]byte("hello"))
	}))
	defer s.Close()
	b, _ := newGrabberBudget(1, 5)
	v, e := fetchGrabberMetadata(context.Background(), &sailGuardedGrabberClient{client: s.Client()}, s.URL, "", "html", b)
	if e != nil || string(v) != "hello" || b.Bytes != 0 {
		t.Fatal(string(v), e, b.Bytes)
	}
}
