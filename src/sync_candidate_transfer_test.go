package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSyncCandidatePrivateTransportFreshProbeAndQuota(t *testing.T) {
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		if r.Header.Get("User-Agent") != "Captured/1" || r.Header.Get("Accept-Encoding") != "identity" {
			t.Error("wire policy")
		}
		if r.Method == "GET" && r.Header.Get("If-Match") != `"new"` {
			t.Error("wire conditional")
		}
		w.Header().Set("ETag", `"new"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", "5")
		if r.Method == "GET" {
			w.Write([]byte("hello"))
		}
	}))
	defer server.Close()
	old := filepath.Join(t.TempDir(), "original")
	os.WriteFile(old, []byte("old"), 0600)
	sum, n, _ := fileDigest(context.Background(), old)
	b := sailSyncVerifiedBaseline{Source: server.URL, Policy: sailSyncPolicy{Proxy: DownloadProxy{Mode: "direct"}, UserAgent: "Captured/1"}, Local: sailSyncBaseline{Version: 1, Final: old, SHA256: sum, Identity: sailSyncIdentity{ETag: `"old"`, Size: n}}, Representation: sailSyncRepresentation{MediaType: "application/octet-stream"}}
	quota, e := newDownloadQuotaCore(downloadQuotaRecord{Version: 1, PolicyID: "test", Bytes: 100, PeriodSeconds: 100}, func(downloadQuotaRecord) error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	var sink bytes.Buffer
	transfer, e := transferSailSyncCandidate(context.Background(), b, quota, nil, &sink)
	if e != nil {
		t.Fatal(e)
	}
	if sink.String() != "hello" || len(methods) != 2 || methods[0] != "HEAD" || methods[1] != "GET" || transfer.evidence == nil || !transfer.evidence.eof {
		t.Fatal(sink.String(), methods)
	}
	quota.mu.Lock()
	charged := quota.record.Charged
	quota.mu.Unlock()
	if charged != 5 {
		t.Fatal("quota", charged)
	}
	original, _ := os.ReadFile(old)
	if string(original) != "old" {
		t.Fatal("changed original")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = transferSailSyncCandidate(ctx, b, quota, nil, io.Discard); e == nil {
		t.Fatal("canceled transfer")
	}
}
func TestSyncCandidateWireRejectsAmbiguousHeadersBeforeNetwork(t *testing.T) {
	p := candidateFixture(t)
	calls := 0
	transport := syncCandidateWireTransport{plan: p, base: syncCandidateRoundTrip(func(*http.Request) (*http.Response, error) { calls++; return nil, context.Canceled })}
	for name, mutate := range map[string]func(*http.Request){
		"duplicate": func(r *http.Request) { r.Header["if-match"] = []string{`"new"`} },
		"ifrange":   func(r *http.Request) { r.Header.Set("If-Range", `"new"`) },
		"range":     func(r *http.Request) { r.Header.Set("Range", "bytes=0-") },
		"auth":      func(r *http.Request) { r.Header.Set("Authorization", "Bearer fixture") },
		"host":      func(r *http.Request) { r.Host = "other.test" },
		"source":    func(r *http.Request) { r.URL.Path = "/other" },
	} {
		t.Run(name, func(t *testing.T) {
			req, _ := p.request(context.Background())
			mutate(req)
			if _, e := transport.RoundTrip(req); e == nil {
				t.Fatal("accepted")
			}
		})
	}
	if calls != 0 {
		t.Fatal("unsafe request reached network")
	}
}

type syncCandidateRoundTrip func(*http.Request) (*http.Response, error)

func (f syncCandidateRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
