package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func candidateFixture(t *testing.T) sailSyncCandidatePlan {
	t.Helper()
	baseline := sailSyncVerifiedBaseline{Source: "https://example.test/file", Policy: sailSyncPolicy{Proxy: DownloadProxy{Mode: "direct"}, UserAgent: "Captured/1"}, Local: sailSyncBaseline{Version: 1, Final: t.TempDir() + "/original", SHA256: strings.Repeat("0", 64), Identity: sailSyncIdentity{ETag: `"old"`, Size: 3}}, Representation: sailSyncRepresentation{MediaType: "application/octet-stream"}}
	plan, e := newSailSyncCandidatePlan(baseline, sailSyncProbe{Identity: sailSyncIdentity{ETag: `"new"`, Size: 5}, Representation: baseline.Representation})
	if e != nil {
		t.Fatal(e)
	}
	return plan
}
func TestSyncCandidateConditionalResponseContract(t *testing.T) {
	p := candidateFixture(t)
	response := func() *http.Response {
		r, e := p.request(context.Background())
		if e != nil {
			t.Fatal(e)
		}
		return &http.Response{StatusCode: 200, Request: r, ContentLength: 5, Header: http.Header{"Etag": {`"new"`}, "Content-Type": {"application/octet-stream"}}}
	}
	good := response()
	evidence, e := p.accept(good)
	if e != nil {
		t.Fatal(e)
	}
	if good.Request.Header.Get("If-Match") != `"new"` || good.Request.Header.Get("Accept-Encoding") != "identity" || good.Request.UserAgent() != "Captured/1" {
		t.Fatal("request binding")
	}
	if _, e = io.Copy(io.Discard, evidence.observeBody(strings.NewReader("hello"))); e != nil || !evidence.eof || evidence.n != 5 {
		t.Fatal(e)
	}
	for name, mutate := range map[string]func(*http.Response){
		"precondition":  func(r *http.Response) { r.StatusCode = 412 },
		"redirect":      func(r *http.Response) { r.StatusCode = 302 },
		"partial":       func(r *http.Response) { r.StatusCode = 206 },
		"etag":          func(r *http.Response) { r.Header.Set("ETag", `"newer"`) },
		"size":          func(r *http.Response) { r.ContentLength = 6 },
		"mime":          func(r *http.Response) { r.Header.Set("Content-Type", "text/html") },
		"encoding":      func(r *http.Response) { r.Header.Set("Content-Encoding", "gzip") },
		"conditional":   func(r *http.Response) { r.Request.Header.Del("If-Match") },
		"range":         func(r *http.Response) { r.Request.Header.Set("Range", "bytes=0-") },
		"content-range": func(r *http.Response) { r.Header.Set("Content-Range", "bytes 0-4/5") },
		"source":        func(r *http.Response) { r.Request.URL.Path = "/other" },
		"policy":        func(r *http.Response) { r.Request.Header.Set("User-Agent", "Changed/1") },
	} {
		t.Run(name, func(t *testing.T) {
			r := response()
			mutate(r)
			if _, e := p.accept(r); e == nil {
				t.Fatal("accepted drift")
			}
		})
	}
}
func TestSyncCandidatePlanNoUnchangedOrWeakOrPolicyDrift(t *testing.T) {
	p := candidateFixture(t)
	for name, mutate := range map[string]func(*sailSyncVerifiedBaseline, *sailSyncProbe){
		"unchanged":      func(b *sailSyncVerifiedBaseline, v *sailSyncProbe) { v.Identity = b.Local.Identity },
		"weak":           func(b *sailSyncVerifiedBaseline, v *sailSyncProbe) { v.Identity.ETag = `W/"new"` },
		"representation": func(b *sailSyncVerifiedBaseline, v *sailSyncProbe) { v.Representation.MediaType = "text/html" },
		"environment":    func(b *sailSyncVerifiedBaseline, v *sailSyncProbe) { b.Policy.Proxy.Mode = "environment" },
		"query":          func(b *sailSyncVerifiedBaseline, v *sailSyncProbe) { b.Source += "?token=private" },
	} {
		t.Run(name, func(t *testing.T) {
			b := p.baseline
			v := sailSyncProbe{Identity: p.current, Representation: b.Representation}
			mutate(&b, &v)
			if _, e := newSailSyncCandidatePlan(b, v); e == nil {
				t.Fatal("unsafe plan")
			}
		})
	}
}

func TestSyncCandidateFinishPreservesOriginalAndSeparateVerifiedBytes(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"new"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", "5")
		if r.Method == "GET" {
			if r.Header.Get("If-Match") != `"new"` {
				t.Error("missing conditional")
			}
			w.Write([]byte("hello"))
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	old := filepath.Join(dir, "original.bin")
	candidate := filepath.Join(dir, "candidate.bin")
	if e := os.WriteFile(old, []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	digest, n, e := fileDigest(context.Background(), old)
	if e != nil {
		t.Fatal(e)
	}
	b := sailSyncVerifiedBaseline{Source: server.URL, Policy: sailSyncPolicy{Proxy: DownloadProxy{Mode: "direct"}, UserAgent: "Captured/1"}, Local: sailSyncBaseline{Version: 1, Final: old, SHA256: digest, Identity: sailSyncIdentity{ETag: `"old"`, Size: n}}, Representation: sailSyncRepresentation{MediaType: "application/octet-stream"}}
	p, e := newSailSyncCandidatePlan(b, sailSyncProbe{Identity: sailSyncIdentity{ETag: `"new"`, Size: 5}, Representation: b.Representation})
	if e != nil {
		t.Fatal(e)
	}
	req, _ := p.request(context.Background())
	client, e := p.transfer.client(nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.CloseIdleConnections()
	response, e := client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer response.Body.Close()
	observer, e := p.accept(response)
	if e != nil {
		t.Fatal(e)
	}
	bytes, e := io.ReadAll(observer.observeBody(response.Body))
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(candidate, bytes, 0600); e != nil {
		t.Fatal(e)
	}
	sum, size, _ := fileDigest(context.Background(), candidate)
	receipt := &FilePublishReceipt{Final: candidate, SHA256: sum, Size: size}
	verified, e := p.finish(context.Background(), observer, receipt)
	if e != nil || verified.Local.Final != candidate {
		t.Fatal(e)
	}
	if bytes, _ := os.ReadFile(old); string(bytes) != "old" {
		t.Fatal("original changed")
	}
	bad := *receipt
	bad.Final = old
	if _, e = p.finish(context.Background(), observer, &bad); e == nil {
		t.Fatal("original selected as candidate")
	}
	hard := filepath.Join(dir, "hardlink.bin")
	if e = os.Link(old, hard); e == nil {
		bad.Final = hard
		if _, e = p.finish(context.Background(), observer, &bad); e == nil {
			t.Fatal("same file candidate")
		}
	}
	os.WriteFile(old, []byte("edit"), 0600)
	if _, e = p.finish(context.Background(), observer, receipt); e == nil {
		t.Fatal("changed original allowed")
	}
}
