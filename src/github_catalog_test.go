package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A rate limit must not turn into a failed check: the last good catalogue is used instead.
func TestCatalogFallsBackToLastGoodAnswer(t *testing.T) {
	catalogCacheDir = t.TempDir()
	ok := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ok {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Write([]byte(`[{"good":true}]`))
	}))
	defer srv.Close()
	body, err := fetchGitHubCatalog(context.Background(), "test-catalog", srv.URL, "Sail-Test")
	if err != nil || string(body) != `[{"good":true}]` {
		t.Fatalf("first fetch: %v %q", err, body)
	}
	ok = false
	body, err = fetchGitHubCatalog(context.Background(), "test-catalog", srv.URL, "Sail-Test")
	if err != nil {
		t.Fatalf("rate limit surfaced as a failure: %v", err)
	}
	if string(body) != `[{"good":true}]` {
		t.Fatalf("fallback body %q", body)
	}
}

// With nothing cached the failure is still reported, so a real outage is not hidden.
func TestCatalogReportsFailureWithoutCache(t *testing.T) {
	catalogCacheDir = t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	if _, err := fetchGitHubCatalog(context.Background(), "test-empty", srv.URL, "Sail-Test"); err == nil {
		t.Fatal("a failure with no cached answer must be reported")
	}
}
