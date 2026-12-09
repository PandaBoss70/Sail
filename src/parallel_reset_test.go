package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

// One of four ranged connections is cut mid-body, once. The download must finish with the right bytes instead of
// failing on the single reset.
func TestParallelDownloadSurvivesOneConnectionReset(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), 1<<19) // 8 MiB
	var cut atomic.Int32
	var ranged atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		rg := r.Header.Get("Range")
		if r.Method == "HEAD" || rg == "" {
			w.Header().Set("Content-Length", fmt.Sprint(len(data)))
			if r.Method != "HEAD" {
				w.Write(data)
			}
			return
		}
		var start, end int
		fmt.Sscanf(strings.TrimPrefix(rg, "bytes="), "%d-%d", &start, &end)
		if end >= len(data) {
			end = len(data) - 1
		}
		ranged.Add(1)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
		w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
		w.WriteHeader(206)
		if start > 0 && cut.Add(1) == 1 {
			w.Write(data[start : start+(end-start)/2])
			w.(http.Flusher).Flush()
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close() // the connection drops with half the range sent
			return
		}
		w.Write(data[start : end+1])
	}))
	defer s.Close()
	a := testApp(t)
	a.state.MaxConnections = 4
	j := &Job{ID: "reset", URL: s.URL, Name: "big.bin", Status: "downloading", Running: true}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	if j.Status != "complete" {
		t.Fatalf("status %q error %q (range requests %d, cut %d)", j.Status, j.Error, ranged.Load(), cut.Load())
	}
	if cut.Load() < 1 {
		t.Fatalf("the reset never happened (range requests %d)", ranged.Load())
	}
	dest, _ := a.paths(j)
	b, e := os.ReadFile(dest)
	if e != nil || !bytes.Equal(b, data) {
		t.Fatalf("wrong bytes: %v", e)
	}
	t.Logf("completed after %d range requests, one cut mid-body", ranged.Load())
}
