package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestDynamicProbePinsOneUseRedirectBeforeRanges(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 1200000)
	var original, final atomic.Int32
	var s *httptest.Server
	s = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/original" {
			if original.Add(1) > 1 {
				w.WriteHeader(410)
				return
			}
			http.Redirect(w, r, s.URL+"/final", 302)
			return
		}
		final.Add(1)
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
	}))
	defer s.Close()
	client := transferClientForProxy(DownloadProxy{Mode: "direct"})
	defer client.CloseIdleConnections()
	pinned, total, etag, e := probeDynamicResource(context.Background(), client, func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", s.URL+"/original", nil)
	})
	if e != nil || pinned != s.URL+"/final" {
		t.Fatal(pinned, e)
	}
	layout, _ := initialDynamicLayout(total, etag, 2)
	_, e = runDynamicTransfer(context.Background(), DynamicTransfer{Layout: layout, Workers: 2, MinimumSplit: 65536, Directory: t.TempDir(), Client: client, Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", pinned, nil)
	}, Commit: func(DynamicLayout) error { return nil }})
	if e != nil || original.Load() != 1 || final.Load() < 3 {
		t.Fatal(e, original.Load(), final.Load())
	}
}
