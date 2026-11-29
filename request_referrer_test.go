package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDownloadReferrerPolicy(t *testing.T) {
	for _, tc := range []struct{ target, ref, want string }{
		{"https://example.com/file", "https://example.com/page?token=page#x", "https://example.com/page?token=page"},
		{"https://example.com:443/file", "https://example.com/page?q=x", "https://example.com/page?q=x"},
		{"https://cdn.test/file", "https://example.com/page?token=private#x", "https://example.com/"},
		{"http://cdn.test/file", "https://example.com/page?token=private", ""},
		{"https://cdn.test/file", "https://user:pass@example.com/page", ""},
	} {
		req, _ := http.NewRequest("GET", tc.target, nil)
		setDownloadReferrer(req, tc.ref)
		if req.Referer() != tc.want {
			t.Fatal(tc, req.Referer())
		}
	}
}
func TestActualDownloadUsesPageReferrerAndNoDownloadTokenRedirect(t *testing.T) {
	var seen []string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = append(seen, r.Referer()); w.Write([]byte("ok")) }))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL+"/file", 302) }))
	defer source.Close()
	a := testApp(t)
	j := &Job{ID: "ref", URL: source.URL + "/download?secret=download", Name: "ref.bin", Referrer: source.URL + "/page?secret=page", Folder: t.TempDir(), Status: "downloading", Running: true}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	if j.Status != "complete" {
		t.Fatal(j.Error)
	}
	for _, v := range seen {
		if v != source.URL+"/" {
			t.Fatalf("cross-origin referrer leaked: %s", v)
		}
	}
	b, e := os.ReadFile(filepath.Join(j.Folder, j.Name))
	if e != nil || string(b) != "ok" {
		t.Fatal(e)
	}
}
func TestActualParallelRangesUseReferrer(t *testing.T) {
	payload := make([]byte, 2*1024*1024)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	var source *httptest.Server
	source = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Referer() != source.URL+"/watch" {
			w.WriteHeader(403)
			return
		}
		w.Header().Set("ETag", "\"ref\"")
		w.Header().Set("Accept-Ranges", "bytes")
		http.ServeContent(w, r, "ref.bin", time.Time{}, bytes.NewReader(payload))
	}))
	defer source.Close()
	a := testApp(t)
	a.state.MaxConnections = 4
	j := &Job{ID: "range-ref", URL: source.URL + "/ref.bin", Name: "ref.bin", Referrer: source.URL + "/watch", Folder: t.TempDir(), Status: "downloading", Running: true}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	if j.Status != "complete" || j.SegmentCount != 4 {
		t.Fatal(j.Status, j.Error, j.SegmentCount)
	}
	b, e := os.ReadFile(filepath.Join(j.Folder, j.Name))
	if e != nil || !bytes.Equal(b, payload) {
		t.Fatal("range bytes", e)
	}
}
func TestReferrerRedirectReturnsToOriginalPage(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://page.test/download?private=download", nil)
	setDownloadReferrer(req, "https://page.test/watch?allowed=page#x")
	cdn, _ := http.NewRequest("GET", "https://cdn.test/file", nil)
	if e := downloadRedirect(cdn, []*http.Request{req}); e != nil {
		t.Fatal(e)
	}
	if cdn.Referer() != "https://page.test/" {
		t.Fatal(cdn.Referer())
	}
	back, _ := http.NewRequest("GET", "https://page.test/final", nil)
	if e := downloadRedirect(back, []*http.Request{req, cdn}); e != nil {
		t.Fatal(e)
	}
	if back.Referer() != "https://page.test/watch?allowed=page" {
		t.Fatal(back.Referer())
	}
}
func TestMetadataUsesPageReferrer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Referer() != "http://page.test/" {
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Length", "99")
	}))
	defer srv.Close()
	a := testApp(t)
	a.state.Jobs = []*Job{{ID: "meta", URL: srv.URL, Referrer: "http://page.test/watch?private=x"}}
	w := httptest.NewRecorder()
	a.metadata(w, httptest.NewRequest("GET", "/", nil), "meta")
	if !strings.Contains(w.Body.String(), `"size":99`) {
		t.Fatal(w.Body.String())
	}
}
