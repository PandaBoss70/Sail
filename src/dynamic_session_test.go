package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestProbedConfirmedSharedBudgetAndFinalURLPin(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 1200000)
	for _, budget := range []int{2, 4} {
		t.Run(http.StatusText(200)+string(rune('0'+budget)), func(t *testing.T) {
			var original, total atomic.Int32
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				total.Add(1)
				if r.URL.Path == "/oneuse" {
					if original.Add(1) > 1 {
						w.WriteHeader(410)
						return
					}
					http.Redirect(w, r, server.URL+"/final", 302)
					return
				}
				w.Header().Set("ETag", `"v1"`)
				http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
			}))
			defer server.Close()
			layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 1)
			checkpoint := DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}}}
			_, e := runProbedConfirmedDynamic(context.Background(), confirmedDynamicConfig{Checkpoint: checkpoint, Workers: 1, MinimumSplit: 65536, MaximumRequests: budget, Directory: t.TempDir(), Client: server.Client(), Request: func(ctx context.Context) (*http.Request, error) {
				return http.NewRequestWithContext(ctx, "GET", server.URL+"/oneuse", nil)
			}, Commit: func(DynamicSealedLayout) error { return nil }})
			if budget == 2 && e == nil {
				t.Fatal("HEAD did not consume range budget")
			}
			if budget == 4 && e != nil {
				t.Fatal(e)
			}
			if original.Load() != 1 || total.Load() > int32(budget) {
				t.Fatal(original.Load(), total.Load())
			}
		})
	}
}

func TestPinnedDynamicStripsCrossOriginCredentialsAndRefusesOnwardRedirect(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 1200000)
	for _, onward := range []bool{false, true} {
		t.Run(fmt.Sprint(onward), func(t *testing.T) {
			var leaked, thirdHits atomic.Int32
			third := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { thirdHits.Add(1); w.WriteHeader(500) }))
			defer third.Close()
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-API-Key") != "" || r.Header.Get("Proxy-Authorization") != "" {
					leaked.Add(1)
				}
				if r.Method == "GET" && onward {
					http.Redirect(w, r, third.URL, 302)
					return
				}
				w.Header().Set("ETag", `"v1"`)
				http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
			}))
			defer target.Close()
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) }))
			defer origin.Close()
			layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 1)
			_, e := runProbedConfirmedDynamic(context.Background(), confirmedDynamicConfig{Checkpoint: DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}}}, Workers: 1, MinimumSplit: 65536, Directory: t.TempDir(), Client: transferClientForProxy(DownloadProxy{Mode: "direct"}), Request: func(ctx context.Context) (*http.Request, error) {
				r, e := http.NewRequestWithContext(ctx, "GET", origin.URL, nil)
				r.Header.Set("Authorization", "secret")
				r.Header.Set("Cookie", "private=1")
				r.Header.Set("X-API-Key", "custom-secret")
				r.Header.Set("Proxy-Authorization", "proxy-secret")
				return r, e
			}, Commit: func(DynamicSealedLayout) error { return nil }})
			if onward && e == nil || !onward && e != nil || leaked.Load() != 0 || thirdHits.Load() != 0 {
				t.Fatal(e, leaked.Load(), thirdHits.Load())
			}
		})
	}
}
