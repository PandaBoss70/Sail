package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSyncGETEvidenceBindsPublishedBytesAndRepresentation(t *testing.T) {
	landing := false
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Length", "5")
		w.Header().Set("Content-Type", "application/pdf")
		if landing {
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("ETag", `"login"`)
		}
		if r.Method == "GET" {
			io.WriteString(w, "hello")
		}
	}))
	defer s.Close()
	c := transferClientForProxy(DownloadProxy{Mode: "direct"})
	defer c.CloseIdleConnections()
	request, _ := http.NewRequest("GET", s.URL, nil)
	request.Header.Set("Accept-Encoding", "identity")
	r, e := c.Do(request)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Body.Close()
	observer, e := beginSyncGETEvidence(r, r.Request.URL.String(), DownloadProxy{Mode: "direct"})
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "file")
	f, e := os.Create(path)
	if e != nil {
		t.Fatal(e)
	}
	_, e = io.Copy(f, observer.observeBody(r.Body))
	f.Close()
	if e != nil {
		t.Fatal(e)
	}
	sum, n, e := fileDigest(context.Background(), path)
	if e != nil {
		t.Fatal(e)
	}
	receipt := &FilePublishReceipt{Final: path, SHA256: sum, Size: n}
	b, e := observer.finish(context.Background(), receipt)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = checkCapturedSailSyncBaseline(context.Background(), b); e != nil {
		t.Fatal(e)
	}
	landing = true
	if _, e = checkCapturedSailSyncBaseline(context.Background(), b); e == nil {
		t.Fatal("HTML landing accepted")
	}
	receipt.SHA256 = "bad"
	if _, e = observer.finish(context.Background(), receipt); e == nil {
		t.Fatal("receipt mismatch accepted")
	}
}
func TestSyncGETEvidenceRejectsHEADDecodedPartialAndOverrun(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://example.test/file", nil)
	req.Header.Set("Accept-Encoding", "identity")
	r := &http.Response{Request: req, StatusCode: 200, ContentLength: 5, Header: http.Header{"Etag": []string{`"v1"`}}}
	o, e := beginSyncGETEvidence(r, r.Request.URL.String(), DownloadProxy{Mode: "direct"})
	if e != nil {
		t.Fatal(e)
	}
	o.Write([]byte("abc"))
	if _, e = o.finish(context.Background(), &FilePublishReceipt{}); e == nil {
		t.Fatal("partial accepted")
	}
	if _, e = o.Write([]byte("toolong")); e == nil {
		t.Fatal("overrun accepted")
	}
	r.Uncompressed = true
	if _, e = beginSyncGETEvidence(r, r.Request.URL.String(), DownloadProxy{Mode: "direct"}); e == nil {
		t.Fatal("decoded accepted")
	}
	r.Uncompressed = false
	r.Request.Method = "HEAD"
	if _, e = beginSyncGETEvidence(r, r.Request.URL.String(), DownloadProxy{Mode: "direct"}); e == nil {
		t.Fatal("HEAD accepted")
	}
}

type syncBrokenBody struct{ sent bool }

func (b *syncBrokenBody) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		return copy(p, []byte("hello")), nil
	}
	return 0, errors.New("body failed")
}
func TestSyncGETEvidenceRequiresActualEOF(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://example.test/f", nil)
	req.Header.Set("Accept-Encoding", "identity")
	r := &http.Response{Request: req, StatusCode: 200, ContentLength: 5, Header: http.Header{"Etag": []string{`"v1"`}}}
	o, e := beginSyncGETEvidence(r, r.Request.URL.String(), DownloadProxy{Mode: "direct"})
	if e != nil {
		t.Fatal(e)
	}
	_, e = io.Copy(io.Discard, o.observeBody(&syncBrokenBody{}))
	if e == nil || !o.failed || o.eof {
		t.Fatal("terminal failure ignored")
	}
	if _, e = o.finish(context.Background(), &FilePublishReceipt{}); e == nil {
		t.Fatal("error accepted")
	}
}

func TestSyncGETEvidenceRefusesRedirectDerivedSource(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://example.test/final?secret=token", nil)
	req.Header.Set("Accept-Encoding", "identity")
	r := &http.Response{Request: req, StatusCode: 200, ContentLength: 5, Header: http.Header{"Etag": []string{`"v1"`}}}
	if _, e := beginSyncGETEvidence(r, "https://example.test/original", DownloadProxy{Mode: "direct"}); e == nil {
		t.Fatal("source substituted")
	}
	req.Response = &http.Response{StatusCode: 302}
	if _, e := beginSyncGETEvidence(r, req.URL.String(), DownloadProxy{Mode: "direct"}); e == nil {
		t.Fatal("redirect chain accepted")
	}
}

func TestSyncGETAdmissionRejectsPostTransferValidatorDrift(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"after"`)
		w.Header().Set("Content-Length", "5")
		w.Header().Set("Content-Type", "application/octet-stream")
		if r.Method == "GET" {
			w.Header().Set("ETag", `"before"`)
			io.WriteString(w, "hello")
		}
	}))
	defer s.Close()
	c := transferClientForProxy(DownloadProxy{Mode: "direct"})
	defer c.CloseIdleConnections()
	req, _ := http.NewRequest("GET", s.URL, nil)
	req.Header.Set("Accept-Encoding", "identity")
	r, e := c.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Body.Close()
	o, e := beginSyncGETEvidence(r, s.URL, DownloadProxy{Mode: "direct"})
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "f")
	f, _ := os.Create(path)
	_, e = io.Copy(f, o.observeBody(r.Body))
	f.Close()
	if e != nil {
		t.Fatal(e)
	}
	sum, n, _ := fileDigest(context.Background(), path)
	if _, e = o.finish(context.Background(), &FilePublishReceipt{Final: path, SHA256: sum, Size: n}); e == nil {
		t.Fatal("post-transfer drift admitted")
	}
	if b, e := os.ReadFile(path); e != nil || string(b) != "hello" {
		t.Fatal("published bytes changed")
	}
}
