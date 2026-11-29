package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestSyncPolicyExplicitSnapshotAndRejectsCredentials(t *testing.T) {
	r, _ := http.NewRequest("GET", "https://example.test/f", nil)
	r.Header.Set("User-Agent", "Old/1")
	r.Header.Set("Referer", "https://example.test/from")
	p, e := captureSyncPolicy(r, DownloadProxy{Mode: "manual", URL: "http://localhost:4321"})
	if e != nil || p.UserAgent != "Old/1" || p.Proxy.URL != "http://localhost:4321" {
		t.Fatal(p, e)
	}
	r.Header.Set("User-Agent", "New/1")
	if p.UserAgent != "Old/1" {
		t.Fatal("policy not snapshot")
	}
	r.Header.Set("Referer", "https://user:pass@example.test/from")
	if _, e = captureSyncPolicy(r, DownloadProxy{Mode: "direct"}); e == nil {
		t.Fatal("referrer credentials captured")
	}
}

func TestSyncPlanBindsRequestPolicyBeforeResponse(t *testing.T) {
	p, e := planSailSyncTransfer("https://example.test/file", "Captured/1", "https://example.test/from", DownloadProxy{Mode: "direct"})
	if e != nil {
		t.Fatal(e)
	}
	r, e := p.request(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	response := &http.Response{Request: r, StatusCode: 200, ContentLength: 5, Header: http.Header{"Etag": []string{`"v1"`}}}
	if _, e = p.accept(response); e != nil {
		t.Fatal(e)
	}
	r.Header.Set("User-Agent", "Different/1")
	if _, e = p.accept(response); e == nil {
		t.Fatal("changed actual request accepted")
	}
}

func TestSyncPlanClientRouteRedirectAndQuota(t *testing.T) {
	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Host != "source.invalid" || r.Header.Get("Accept-Encoding") != "identity" || r.UserAgent() != "Captured/1" {
			t.Error("captured route/headers wrong")
		}
		if r.URL.Path == "/redirect" {
			w.Header().Set("Location", "http://other.invalid/f")
			w.WriteHeader(302)
			return
		}
		w.Header().Set("Content-Length", "5")
		w.Header().Set("ETag", `"v1"`)
		if r.Method == "GET" {
			io.WriteString(w, "hello")
		}
	}))
	defer proxy.Close()
	p, e := planSailSyncTransfer("http://source.invalid/file", "Captured/1", "", DownloadProxy{Mode: "manual", URL: proxy.URL})
	if e != nil {
		t.Fatal(e)
	}
	q, _ := newDownloadQuotaCore(quotaRecord(), func(downloadQuotaRecord) error { return nil })
	c, e := p.client(q, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer c.CloseIdleConnections()
	r, _ := p.request(context.Background())
	response, e := c.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	o, e := p.accept(response)
	if e != nil {
		t.Fatal(e)
	}
	b, e := io.ReadAll(o.observeBody(response.Body))
	response.Body.Close()
	if e != nil || string(b) != "hello" || !o.eof {
		t.Fatal(e, string(b))
	}
	if _, ok := c.Transport.(downloadQuotaTransport); !ok {
		t.Fatal("quota wrapper missing")
	}
	p.Source = "http://source.invalid/redirect"
	r, _ = p.request(context.Background())
	response, e = c.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	response.Body.Close()
	if response.StatusCode != 302 || hits.Load() != 2 {
		t.Fatal("redirect followed", hits.Load())
	}
	if _, e = p.accept(response); e == nil {
		t.Fatal("redirect admitted")
	}
}

func TestSyncDurableEligibilityNoQueryCredentials(t *testing.T) {
	for _, raw := range []string{"https://example.test/file?token=x", "https://example.test/file?", "https://example.test/file#secret", "https://u:p@example.test/file"} {
		if _, e := planSailSyncTransfer(raw, "", "", DownloadProxy{Mode: "direct"}); e == nil {
			t.Fatal("private URL admitted")
		}
	}
	if _, e := planSailSyncTransfer("https://example.test/file", "", "https://example.test/from?session=x", DownloadProxy{Mode: "direct"}); e == nil {
		t.Fatal("private referrer admitted")
	}
}
