package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestSyncProbeCapturedHeadersOneHeadAndRefusesRedirect(t *testing.T) {
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != "HEAD" || r.UserAgent() != "Captured/1" || r.Header.Get("Accept-Encoding") != "identity" {
			t.Error("wrong probe", r.Method, r.Header)
		}
		if r.URL.Path == "/redirect" {
			w.Header().Set("Location", "/target")
			w.WriteHeader(302)
			return
		}
		w.Header().Set("Content-Length", "12")
		w.Header().Set("ETag", `"v1"`)
	}))
	defer s.Close()
	client := transferClientForProxy(DownloadProxy{Mode: "direct"})
	defer client.CloseIdleConnections()
	v, e := probeSailSyncIdentity(context.Background(), client, s.URL, "Captured/1", "")
	if e != nil || v.Size != 12 || hits.Load() != 1 {
		t.Fatal(v, e, hits.Load())
	}
	_, e = probeSailSyncIdentity(context.Background(), client, s.URL+"/redirect", "Captured/1", "")
	if e == nil || hits.Load() != 2 {
		t.Fatal("followed redirect", e, hits.Load())
	}
}
func TestSyncProbeCancelAndWeakValidator(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/wait" {
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Length", "12")
		w.Header().Set("ETag", `W/"v1"`)
	}))
	defer s.Close()
	client := transferClientForProxy(DownloadProxy{Mode: "direct"})
	defer client.CloseIdleConnections()
	if _, e := probeSailSyncIdentity(context.Background(), client, s.URL, "", ""); e == nil {
		t.Fatal("weak accepted")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, e := probeSailSyncIdentity(ctx, client, s.URL+"/wait", "", ""); e == nil {
		t.Fatal("cancel ignored")
	}
}

func TestSyncProbeReportsLandingRepresentation(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"login"`)
		w.Header().Set("Content-Length", "12")
		w.Header().Set("Content-Type", "text/html")
	}))
	defer s.Close()
	c := transferClientForProxy(DownloadProxy{Mode: "direct"})
	defer c.CloseIdleConnections()
	v, e := probeSailSyncRepresentation(context.Background(), c, s.URL, "", "")
	if e != nil || v.Representation.MediaType != "text/html" {
		t.Fatal(v, e)
	}
	if compareSyncRepresentation(sailSyncRepresentation{MediaType: "application/pdf"}, v.Representation) == nil {
		t.Fatal("landing not reviewable")
	}
}
