package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Regression tests for the download-engine audit fixes E1, E2, E3, E5, E7, E8, Q1, D1 and R3.

func auditData(n int) []byte {
	data := make([]byte, n)
	for i := range data {
		data[i] = byte(i % 251)
	}
	return data
}

func auditJob(t *testing.T, a *App, id, rawURL, name string) *Job {
	t.Helper()
	folder := t.TempDir()
	j := &Job{ID: id, URL: rawURL, Name: name, Folder: folder, QueueID: "main", Status: "downloading", Running: true, Total: -1}
	a.state.Jobs = []*Job{j}
	return j
}

func auditWritePart(t *testing.T, a *App, j *Job, data []byte) {
	t.Helper()
	_, part := a.paths(j)
	if e := os.MkdirAll(filepath.Dir(part), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(part, data, 0600); e != nil {
		t.Fatal(e)
	}
}

func auditFinal(t *testing.T, a *App, j *Job) []byte {
	t.Helper()
	final, _ := a.paths(j)
	got, e := os.ReadFile(final)
	if e != nil {
		t.Fatal(e)
	}
	return got
}

// E1: a server that caps each range answer must not make a resume impossible; Sail asks for the
// next range until the file is complete, with a known total and with "/*".
func TestCappedRangeResumeContinues(t *testing.T) {
	for _, unknownTotal := range []bool{false, true} {
		t.Run(fmt.Sprint("unknownTotal=", unknownTotal), func(t *testing.T) {
			data := auditData(100000)
			var mu sync.Mutex
			var starts []int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v1"`)
				if r.Method == "HEAD" {
					w.Header().Set("Accept-Ranges", "bytes")
					w.Header().Set("Content-Length", fmt.Sprint(len(data)))
					return
				}
				var start int64
				if _, e := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &start); e != nil {
					w.Write(data)
					return
				}
				mu.Lock()
				starts = append(starts, start)
				mu.Unlock()
				if start >= int64(len(data)) {
					w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(data)))
					w.WriteHeader(416)
					return
				}
				end := start + 19999
				if end >= int64(len(data)) {
					end = int64(len(data)) - 1
				}
				total := fmt.Sprint(len(data))
				if unknownTotal {
					total = "*"
				}
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%s", start, end, total))
				w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
				w.WriteHeader(206)
				w.Write(data[start : end+1])
			}))
			defer srv.Close()
			a := testApp(t)
			j := auditJob(t, a, "capped", srv.URL+"/file.bin", "file.bin")
			j.ETag = `"v1"`
			auditWritePart(t, a, j, data[:40000])
			a.download(context.Background(), j)
			if j.Status != "complete" {
				t.Fatal(j.Status, j.Error)
			}
			if got := auditFinal(t, a, j); !bytes.Equal(got, data) {
				t.Fatal("published bytes differ")
			}
			mu.Lock()
			defer mu.Unlock()
			want := []int64{40000, 60000, 80000}
			if unknownTotal {
				want = append(want, 100000)
			}
			if fmt.Sprint(starts) != fmt.Sprint(want) {
				t.Fatalf("range starts %v, want %v", starts, want)
			}
		})
	}
}

// E2: a part that already holds every byte is answered 416 and must be published, not error;
// a part longer than the file restarts from zero.
func TestResumeCompletePart416Finalizes(t *testing.T) {
	data := auditData(60000)
	newServer := func() *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"v1"`)
			if r.Method == "HEAD" {
				w.Header().Set("Accept-Ranges", "bytes")
				w.Header().Set("Content-Length", fmt.Sprint(len(data)))
				return
			}
			if r.Header.Get("Range") != "" {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(data)))
				w.WriteHeader(416)
				w.Write([]byte("range not satisfiable"))
				return
			}
			w.Write(data)
		}))
	}
	t.Run("complete part publishes", func(t *testing.T) {
		srv := newServer()
		defer srv.Close()
		a := testApp(t)
		j := auditJob(t, a, "done", srv.URL+"/file.bin", "file.bin")
		j.ETag, j.Total = `"v1"`, int64(len(data))
		auditWritePart(t, a, j, data)
		a.download(context.Background(), j)
		if j.Status != "complete" {
			t.Fatal(j.Status, j.Error)
		}
		if got := auditFinal(t, a, j); !bytes.Equal(got, data) {
			t.Fatal("published bytes differ")
		}
	})
	t.Run("oversized part restarts", func(t *testing.T) {
		srv := newServer()
		defer srv.Close()
		a := testApp(t)
		j := auditJob(t, a, "over", srv.URL+"/file.bin", "file.bin")
		j.ETag, j.Total = `"v1"`, int64(len(data))
		auditWritePart(t, a, j, append(append([]byte{}, data...), auditData(5000)...))
		a.download(context.Background(), j)
		if j.Status != "complete" {
			t.Fatal(j.Status, j.Error)
		}
		if got := auditFinal(t, a, j); !bytes.Equal(got, data) {
			t.Fatal("published bytes differ")
		}
	})
}

// E3: a compressed body is never saved as the file, in one stream or in parallel segments.
func TestContentEncodingRejected(t *testing.T) {
	t.Run("single stream", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"v1"`)
			if r.Method == "HEAD" {
				w.Header().Set("Content-Length", "5000")
				return
			}
			w.Header().Set("Content-Encoding", "gzip")
			w.Write([]byte("compressed bytes, not the file"))
		}))
		defer srv.Close()
		a := testApp(t)
		j := auditJob(t, a, "gzip1", srv.URL+"/file.bin", "file.bin")
		a.download(context.Background(), j)
		if j.Status != "error" || !strings.Contains(j.Error, "compressed") {
			t.Fatal(j.Status, j.Error)
		}
		final, part := a.paths(j)
		if _, e := os.Stat(final); !os.IsNotExist(e) {
			t.Fatal("a compressed body was published")
		}
		if _, e := os.Stat(part); !os.IsNotExist(e) {
			t.Fatal("a compressed body was written to the part file")
		}
	})
	parallelGzip := func(singleIdentity bool) (*httptest.Server, []byte) {
		data := auditData(2 * 1024 * 1024)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Accept-Ranges", "bytes")
			if r.Method == "HEAD" {
				w.Header().Set("Content-Length", fmt.Sprint(len(data)))
				return
			}
			if r.Header.Get("Range") != "" {
				var start, end int64
				fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end)
				w.Header().Set("Content-Encoding", "gzip")
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
				w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
				w.WriteHeader(206)
				w.Write(data[start : end+1])
				return
			}
			if !singleIdentity {
				w.Header().Set("Content-Encoding", "gzip")
			}
			w.Write(data)
		}))
		return srv, data
	}
	t.Run("parallel segments and single both compressed", func(t *testing.T) {
		srv, _ := parallelGzip(false)
		defer srv.Close()
		a := testApp(t)
		j := auditJob(t, a, "gzip2", srv.URL+"/big.bin", "big.bin")
		a.download(context.Background(), j)
		if j.Status != "error" || !strings.Contains(j.Error, "compressed") {
			t.Fatal(j.Status, j.Error)
		}
		final, _ := a.paths(j)
		if _, e := os.Stat(final); !os.IsNotExist(e) {
			t.Fatal("compressed segment bytes were published")
		}
	})
	t.Run("parallel segments compressed, single identity falls back", func(t *testing.T) {
		srv, data := parallelGzip(true)
		defer srv.Close()
		a := testApp(t)
		j := auditJob(t, a, "gzip3", srv.URL+"/big.bin", "big.bin")
		a.download(context.Background(), j)
		if j.Status != "complete" {
			t.Fatal(j.Status, j.Error)
		}
		if got := auditFinal(t, a, j); !bytes.Equal(got, data) {
			t.Fatal("published bytes differ")
		}
	})
}

// E5: segment requests carry If-Range, never If-Match.
func TestParallelSegmentUsesIfRangeNotIfMatch(t *testing.T) {
	data := auditData(2 * 1024 * 1024)
	var mu sync.Mutex
	var ifRanges []string
	var ifMatchSeen atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-Match") != "" {
			ifMatchSeen.Store(true)
			w.WriteHeader(412)
			return
		}
		if v := r.Header.Get("If-Range"); v != "" {
			mu.Lock()
			ifRanges = append(ifRanges, v)
			mu.Unlock()
		}
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(w, r, "big.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	}))
	defer srv.Close()
	a := testApp(t)
	j := auditJob(t, a, "ifrange", srv.URL+"/big.bin", "big.bin")
	a.download(context.Background(), j)
	if j.Status != "complete" {
		t.Fatal(j.Status, j.Error)
	}
	if got := auditFinal(t, a, j); !bytes.Equal(got, data) {
		t.Fatal("published bytes differ")
	}
	if ifMatchSeen.Load() {
		t.Fatal("a segment request carried If-Match")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ifRanges) == 0 {
		t.Fatal("no segment request carried If-Range")
	}
	for _, v := range ifRanges {
		if v != `"v1"` {
			t.Fatalf("If-Range %q", v)
		}
	}
}

// E7: a 429 in parallel mode propagates as a transient error honouring Retry-After, instead of
// immediately hammering the same server with a single-stream request.
func TestParallelRateLimitPropagatesRetryAfter(t *testing.T) {
	data := auditData(2 * 1024 * 1024)
	var rangeGets, plainGets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Method == "HEAD" {
			w.Header().Set("Content-Length", fmt.Sprint(len(data)))
			return
		}
		if r.Header.Get("Range") != "" {
			rangeGets.Add(1)
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(429)
			return
		}
		plainGets.Add(1)
		w.Write(data)
	}))
	defer srv.Close()
	a := testApp(t)
	j := auditJob(t, a, "limited", srv.URL+"/big.bin", "big.bin")
	before := time.Now().Unix()
	a.download(context.Background(), j)
	if j.Status != "error" {
		t.Fatal(j.Status, j.Error)
	}
	if plainGets.Load() != 0 {
		t.Fatal("a rate limit fell back to an immediate single-stream request")
	}
	if rangeGets.Load() == 0 {
		t.Fatal("no segment request was made")
	}
	if j.RetryCount != 1 || j.RetryAt < before+115 || j.RetryAt > before+125 {
		t.Fatalf("Retry-After not honoured: count %d retryAt %d (before %d)", j.RetryCount, j.RetryAt, before)
	}
}

// E8: a segment server that sends the exact range then holds the body open is cut off by the
// stall guard on the tail read, and the download finishes through the fallback.
func TestParallelSegmentTailStallGuard(t *testing.T) {
	oldLimit := stallLimit
	stallLimit = 300 * time.Millisecond
	defer func() { stallLimit = oldLimit }()
	data := auditData(2 * 1024 * 1024)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Method == "HEAD" {
			w.Header().Set("Content-Length", fmt.Sprint(len(data)))
			return
		}
		if r.Header.Get("Range") == "" {
			w.Write(data)
			return
		}
		var start, end int64
		fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
		w.WriteHeader(206)
		w.Write(data[start : end+1])
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		<-release // hold the chunked body open after the exact range
	}))
	defer srv.Close()
	defer close(release) // runs before srv.Close, so blocked segment handlers can finish
	a := testApp(t)
	j := auditJob(t, a, "tail", srv.URL+"/big.bin", "big.bin")
	done := make(chan struct{})
	go func() {
		a.download(context.Background(), j)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the segment tail read hung past the stall guard")
	}
	if j.Status != "complete" {
		t.Fatal(j.Status, j.Error)
	}
	if got := auditFinal(t, a, j); !bytes.Equal(got, data) {
		t.Fatal("published bytes differ")
	}
}

// Q1: a due scheduled job does not start while its queue is held; it starts once the queue runs.
func TestScheduledJobWaitsForHeldQueue(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("scheduled")) }))
	defer srv.Close()
	a := testApp(t)
	a.state.Queues = append(a.state.Queues, &DownloadQueue{ID: "extra", Name: "Extra", Folder: t.TempDir(), Concurrent: 1, Running: false})
	j := &Job{ID: "due", URL: srv.URL + "/due.bin", Name: "due.bin", Folder: t.TempDir(), QueueID: "extra", Status: "scheduled", ScheduledAt: time.Now().Unix() - 1, Total: -1}
	a.state.Jobs = []*Job{j}
	a.scheduleStep()
	a.mu.Lock()
	running, status := j.Running, j.Status
	a.mu.Unlock()
	if running || status != "scheduled" {
		t.Fatalf("due job started in a held queue: running %t status %s", running, status)
	}
	a.mu.Lock()
	a.queueByID("extra").Running = true
	a.mu.Unlock()
	a.scheduleStep()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		done := j.Status == "complete"
		a.mu.Unlock()
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("due job did not start after its queue resumed")
}

// D1: Overwrite keeps the existing file until the finished download is published.
func TestOverwriteReplacesOnlyAtPublish(t *testing.T) {
	t.Run("scheduled decision keeps the old file", func(t *testing.T) {
		a := testApp(t)
		folder := t.TempDir()
		os.WriteFile(filepath.Join(folder, "file.zip"), []byte("old"), 0600)
		j := prepareTest(t, a, "file.zip")
		w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "schedule", "Name": "file.zip", "Folder": folder, "ScheduledAt": time.Now().Add(time.Hour).Unix(), "Overwrite": true})
		if w.Code != 200 || j.Status != "scheduled" || !j.OverwriteDestination {
			t.Fatal(w.Code, w.Body.String(), j.Status, j.OverwriteDestination)
		}
		if d, _ := os.ReadFile(filepath.Join(folder, "file.zip")); string(d) != "old" {
			t.Fatal("the old file was removed at decision time")
		}
	})
	t.Run("successful download replaces it at publish", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("new-content")) }))
		defer srv.Close()
		a := testApp(t)
		j := auditJob(t, a, "ow1", srv.URL+"/file.bin", "file.bin")
		j.OverwriteDestination = true
		os.WriteFile(filepath.Join(j.Folder, "file.bin"), []byte("old"), 0600)
		a.download(context.Background(), j)
		if j.Status != "complete" {
			t.Fatal(j.Status, j.Error)
		}
		if got := auditFinal(t, a, j); string(got) != "new-content" {
			t.Fatalf("final %q", got)
		}
		if j.OverwriteDestination {
			t.Fatal("the Overwrite choice was not consumed by the publish")
		}
		entries, _ := os.ReadDir(j.Folder)
		for _, e := range entries {
			if strings.Contains(e.Name(), ".sail-replaced-") {
				t.Fatal("the moved-aside old file was left behind:", e.Name())
			}
		}
	})
	t.Run("failed download keeps it", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
		defer srv.Close()
		a := testApp(t)
		j := auditJob(t, a, "ow2", srv.URL+"/file.bin", "file.bin")
		j.OverwriteDestination = true
		os.WriteFile(filepath.Join(j.Folder, "file.bin"), []byte("old"), 0600)
		a.download(context.Background(), j)
		if j.Status != "error" {
			t.Fatal(j.Status, j.Error)
		}
		if d, _ := os.ReadFile(filepath.Join(j.Folder, "file.bin")); string(d) != "old" {
			t.Fatal("a failed download deleted the old file")
		}
	})
	t.Run("handle-bound publish replaces it at publish", func(t *testing.T) {
		gatedHandlePublish(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("new-content")) }))
		defer srv.Close()
		a := testApp(t)
		j := auditJob(t, a, "ow4", srv.URL+"/file.bin", "file.bin")
		j.OverwriteDestination = true
		os.WriteFile(filepath.Join(j.Folder, "file.bin"), []byte("old"), 0600)
		a.download(context.Background(), j)
		if j.Status != "complete" {
			t.Fatal(j.Status, j.Error)
		}
		if got := auditFinal(t, a, j); string(got) != "new-content" {
			t.Fatalf("final %q", got)
		}
	})
	t.Run("interrupted publish recovers over the old file", func(t *testing.T) {
		a := testApp(t)
		j := auditJob(t, a, "ow3", "https://example.test/file.bin", "file.bin")
		j.OverwriteDestination = true
		final := filepath.Join(j.Folder, "file.bin")
		staged := filepath.Join(j.Folder, ".sail-ow3.publishing")
		os.WriteFile(final, []byte("old"), 0600)
		os.WriteFile(staged, []byte("new-content"), 0600)
		sum := sha256.Sum256([]byte("new-content"))
		j.PublishReceipt = &FilePublishReceipt{Source: staged, Staged: staged, Final: final, SHA256: fmt.Sprintf("%x", sum), Size: int64(len("new-content"))}
		ok, e := a.recoverPublished(context.Background(), j)
		if !ok || e != nil {
			t.Fatal(ok, e)
		}
		if d, _ := os.ReadFile(final); string(d) != "new-content" {
			t.Fatalf("final %q", d)
		}
	})
}

// R3: offline failures (temporary DNS, refused, unreachable) are retryable; a name that does not
// exist, a certificate failure, an auth refusal and a cancellation are not.
func TestOfflineFailuresAreRetryable(t *testing.T) {
	retryable := []error{
		&net.DNSError{Err: "temporary failure in name resolution", IsTemporary: true},
		&net.DNSError{Err: "server misbehaving", IsTimeout: true},
		&url.Error{Op: "Get", URL: "http://example.test/file", Err: &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}},
		syscall.Errno(101), // network is unreachable
		errors.New("dial tcp 203.0.113.1:443: connect: network is unreachable"),
		errors.New("dial tcp: lookup example.test: temporary failure in name resolution"),
	}
	for _, e := range retryable {
		if !retryableTransferError(e) {
			t.Fatal("not retryable:", e)
		}
	}
	notRetryable := []error{
		&net.DNSError{Err: "no such host", IsNotFound: true},
		errors.New("x509: certificate signed by unknown authority"),
		errors.New("HTTP 403"),
		errProxyLoginRefused,
		context.Canceled,
	}
	for _, e := range notRetryable {
		if retryableTransferError(e) {
			t.Fatal("retryable but must not be:", e)
		}
	}
	j := &Job{ID: "offline", RetryPolicy: &DownloadRetryPolicy{MaxRetries: 3, DelaySeconds: 5}}
	now := time.Now()
	armDownloadRetry(j, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, now)
	if j.RetryAt != now.Unix()+5 || j.RetryCount != 1 {
		t.Fatal("a refused connection did not arm a retry", j.RetryAt, j.RetryCount)
	}
}
