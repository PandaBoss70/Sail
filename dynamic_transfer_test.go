package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDynamicTransferActualBusySpanSplitAndExactAssembly(t *testing.T) {
	payload := bytes.Repeat([]byte("dynamic-data"), 200000)
	var active, peak atomic.Int32
	var mu sync.Mutex
	ranges := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); v > old && !peak.CompareAndSwap(old, v); old = peak.Load() {
		}
		mu.Lock()
		ranges = append(ranges, r.Header.Get("Range"))
		mu.Unlock()
		w.Header().Set("ETag", `"v1"`)
		if strings.HasPrefix(r.Header.Get("Range"), "bytes=0-") {
			rec := httptest.NewRecorder()
			rec.Header().Set("ETag", `"v1"`)
			http.ServeContent(rec, r, "a", time.Time{}, bytes.NewReader(payload))
			for k, values := range rec.Header() {
				w.Header()[k] = values
			}
			w.WriteHeader(rec.Code)
			body := rec.Body.Bytes()
			for len(body) > 0 {
				n := 8192
				if n > len(body) {
					n = len(body)
				}
				select {
				case <-r.Context().Done():
					return
				case <-time.After(time.Millisecond):
				}
				if _, e := w.Write(body[:n]); e != nil {
					return
				}
				w.(http.Flusher).Flush()
				body = body[n:]
			}
			return
		}
		http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 2)
	dir := t.TempDir()
	commits := 0
	c := DynamicTransfer{Layout: layout, Workers: 2, MinimumSplit: 65536, Directory: dir, Client: server.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	}, Commit: func(next DynamicLayout) error { commits++; return validateDynamicLayout(next) }}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, e := runDynamicTransfer(ctx, c)
	if e != nil {
		t.Fatal(e)
	}
	if commits == 0 || len(result.Spans) <= 2 {
		t.Fatal("busy span never split", commits)
	}
	target := filepath.Join(dir, "assembled")
	if e := assembleDynamicTransfer(ctx, dir, target, result); e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(target)
	if !bytes.Equal(got, payload) {
		t.Fatal("payload mismatch")
	}
	// Server handlers may finish cancellation after the client connection closes.
	// Client-side socket cap must be instrumented separately before integration.
	mu.Lock()
	defer mu.Unlock()
	if len(ranges) <= 2 {
		t.Fatal(ranges)
	}
	t.Log("split commits", commits, "ranges", ranges, "peak", peak.Load())
}
func TestDynamicTransferFailedSplitCommitOldLayoutResumes(t *testing.T) {
	payload := bytes.Repeat([]byte("r"), 1024*1024)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		if strings.HasPrefix(r.Header.Get("Range"), "bytes=0-") {
			time.Sleep(50 * time.Millisecond)
		}
		http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 2)
	dir := t.TempDir()
	sentinel := errors.New("save failed")
	c := DynamicTransfer{Layout: layout, Workers: 2, MinimumSplit: 32768, Directory: dir, Client: server.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	}, Commit: func(next DynamicLayout) error { return sentinel }}
	result, e := runDynamicTransfer(context.Background(), c)
	if !errors.Is(e, sentinel) || len(result.Spans) != 2 {
		t.Fatal(e, result)
	}
	c.Layout = result
	c.Workers = 1
	c.Commit = func(next DynamicLayout) error { t.Fatal("singleworker must not split"); return nil }
	result, e = runDynamicTransfer(context.Background(), c)
	if e != nil {
		t.Fatal(e)
	}
	if e = assembleDynamicTransfer(context.Background(), dir, filepath.Join(dir, "result"), result); e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "result"))
	if !bytes.Equal(got, payload) {
		t.Fatal("resume mismatch")
	}
}

func TestDynamicTransferCancelDurableRestartAndSocketBound(t *testing.T) {
	payload := bytes.Repeat([]byte("restart-data"), 200000)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		rec := httptest.NewRecorder()
		rec.Header().Set("ETag", `"v1"`)
		http.ServeContent(rec, r, "a", time.Time{}, bytes.NewReader(payload))
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		data := rec.Body.Bytes()
		for len(data) > 0 {
			n := 16384
			if n > len(data) {
				n = len(data)
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(time.Millisecond):
			}
			if _, e := w.Write(data[:n]); e != nil {
				return
			}
			w.(http.Flusher).Flush()
			data = data[n:]
		}
	}))
	defer server.Close()
	var sockets, peak atomic.Int32
	transport := &http.Transport{MaxConnsPerHost: 2, MaxIdleConns: 2, MaxIdleConnsPerHost: 2, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, e := (&net.Dialer{}).DialContext(ctx, network, address)
		if e != nil {
			return nil, e
		}
		v := sockets.Add(1)
		for old := peak.Load(); v > old && !peak.CompareAndSwap(old, v); old = peak.Load() {
		}
		return &dynamicCountConn{Conn: conn, onClose: func() { sockets.Add(-1) }}, nil
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 2)
	dir := t.TempDir()
	saved := filepath.Join(dir, "layout.json")
	persist := func(next DynamicLayout) error {
		b, e := json.Marshal(next)
		if e != nil {
			return e
		}
		return os.WriteFile(saved, b, 0600)
	}
	persist(layout)
	var bytesSeen atomic.Int64
	ctx, cancel := context.WithCancel(context.Background())
	c := DynamicTransfer{Layout: layout, Workers: 2, MinimumSplit: 65536, Directory: dir, Client: client, Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	}, Commit: persist, Progress: func(_ string, n int64) {
		if bytesSeen.Add(n) > 250000 {
			cancel()
		}
	}}
	_, e := runDynamicTransfer(ctx, c)
	if !errors.Is(e, context.Canceled) {
		t.Fatal("cancel", e)
	}
	raw, _ := os.ReadFile(saved)
	json.Unmarshal(raw, &layout)
	c.Layout = layout
	c.Progress = nil
	result, e := runDynamicTransfer(context.Background(), c)
	if e != nil {
		t.Fatal(e)
	}
	out := filepath.Join(dir, "result")
	if e = assembleDynamicTransfer(context.Background(), dir, out, result); e != nil {
		t.Fatal(e)
	}
	data, _ := os.ReadFile(out)
	if !bytes.Equal(data, payload) {
		t.Fatal("restart mismatch")
	}
	if peak.Load() > 2 {
		t.Fatal("client socket cap", peak.Load())
	}
	t.Log("client peak sockets", peak.Load())
}

type dynamicCountConn struct {
	net.Conn
	once    sync.Once
	onClose func()
}

func (c *dynamicCountConn) Close() error { e := c.Conn.Close(); c.once.Do(c.onClose); return e }

func TestDynamicTransferRejectsBadResponsesAndPartState(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 10000)
	for _, mode := range []string{"ignored", "wrongrange", "etag", "encoded", "short", "extra"} {
		t.Run(mode, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v1"`)
				if mode == "ignored" {
					w.Write(payload)
					return
				}
				w.Header().Set("Content-Range", "bytes 0-9999/10000")
				if mode == "wrongrange" {
					w.Header().Set("Content-Range", "bytes 1-10000/10000")
				}
				if mode == "etag" {
					w.Header().Set("ETag", `"v2"`)
				}
				if mode == "encoded" {
					w.Header().Set("Content-Encoding", "gzip")
				}
				w.Header().Set("Content-Length", "10000")
				if mode == "extra" {
					w.Header().Set("Content-Length", "10001")
				}
				w.WriteHeader(206)
				if mode == "short" {
					w.Write(payload[:100])
					return
				}
				w.Write(payload)
				if mode == "extra" {
					w.Write([]byte("x"))
				}
			}))
			defer s.Close()
			layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
			dir := t.TempDir()
			_, e := runDynamicTransfer(context.Background(), DynamicTransfer{Layout: layout, Workers: 1, MinimumSplit: 100, Directory: dir, Client: s.Client(), Request: func(ctx context.Context) (*http.Request, error) {
				return http.NewRequestWithContext(ctx, "GET", s.URL, nil)
			}, Commit: func(DynamicLayout) error { return nil }})
			if e == nil {
				t.Fatal(mode, "accepted")
			}
			if mode != "short" {
				if st, e := os.Stat(dynamicPartPath(dir, layout.Spans[0].ID)); e == nil && st.Size() > 0 {
					t.Fatal(mode, "wrote unvalidated body")
				}
			}
		})
	}
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	dir := t.TempDir()
	target := filepath.Join(dir, "existing")
	os.WriteFile(target, []byte("keep"), 0600)
	if e := os.Symlink(target, dynamicPartPath(dir, layout.Spans[0].ID)); e != nil {
		t.Fatal(e)
	}
	if _, e := dynamicPartSizes(dir, layout); e == nil {
		t.Fatal("symlink accepted")
	}
	os.Remove(dynamicPartPath(dir, layout.Spans[0].ID))
	os.WriteFile(dynamicPartPath(dir, layout.Spans[0].ID), make([]byte, 10001), 0600)
	if _, e := dynamicPartSizes(dir, layout); e == nil {
		t.Fatal("overlong part accepted")
	}
	if e := assembleDynamicTransfer(context.Background(), dir, target, layout); e == nil {
		t.Fatal("overwritten existing")
	}
	b, _ := os.ReadFile(target)
	if string(b) != "keep" {
		t.Fatal("existing bytes changed")
	}
}

func TestDynamicTransferManualProxyRedirectAndRetainedRequestHeaders(t *testing.T) {
	payload := bytes.Repeat([]byte("proxied-dynamic"), 100000)
	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.UserAgent() != "DynamicClient/1" || r.Header.Get("Referer") != "http://source.invalid/" {
			t.Error("headers", r.Header)
		}
		if r.URL.Host != "unresolvable.invalid" && r.URL.Host != "redirected.invalid" {
			t.Error(r.URL)
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "http://redirected.invalid/file", 302)
			return
		}
		w.Header().Set("ETag", `"proxy-v1"`)
		http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
	}))
	defer proxy.Close()
	client := transferClientForProxy(DownloadProxy{"manual", proxy.URL, "", "", "", ""})
	defer client.CloseIdleConnections()
	client.Transport.(*http.Transport).MaxConnsPerHost = 2
	layout, _ := initialDynamicLayout(int64(len(payload)), `"proxy-v1"`, 2)
	dir := t.TempDir()
	result, e := runDynamicTransfer(context.Background(), DynamicTransfer{Layout: layout, Workers: 2, MinimumSplit: 65536, Directory: dir, Client: client, Request: func(ctx context.Context) (*http.Request, error) {
		r, e := http.NewRequestWithContext(ctx, "GET", "http://unresolvable.invalid/redirect", nil)
		if e == nil {
			setDownloadUserAgent(r, "DynamicClient/1")
			setDownloadReferrer(r, "http://source.invalid/")
		}
		return r, e
	}, Commit: func(DynamicLayout) error { return nil }})
	if e != nil {
		t.Fatal(e)
	}
	out := filepath.Join(dir, "result")
	if e = assembleDynamicTransfer(context.Background(), dir, out, result); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(out)
	if !bytes.Equal(b, payload) || hits.Load() < 4 {
		t.Fatal("proxy payload", hits.Load())
	}
}
func TestDynamicTransferChangedValidatorKeepsPartial(t *testing.T) {
	layout, _ := initialDynamicLayout(10000, `"old"`, 1)
	dir := t.TempDir()
	part := dynamicPartPath(dir, layout.Spans[0].ID)
	os.WriteFile(part, []byte("retained"), 0600)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"new"`)
		w.Header().Set("Content-Range", "bytes 8-9999/10000")
		w.Header().Set("Content-Length", "9992")
		w.WriteHeader(206)
		w.Write(make([]byte, 9992))
	}))
	defer s.Close()
	_, e := runDynamicTransfer(context.Background(), DynamicTransfer{Layout: layout, Workers: 1, MinimumSplit: 100, Directory: dir, Client: s.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", s.URL, nil)
	}, Commit: func(DynamicLayout) error { return nil }})
	if e == nil {
		t.Fatal("changed accepted")
	}
	b, _ := os.ReadFile(part)
	if string(b) != "retained" {
		t.Fatal("old bytes changed")
	}
}

func TestDynamicTransferSharedMeasuredRateAndPaceCancel(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 256*1024)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 4)
	pacer := &dynamicRatePacer{limit: func() int64 { return 512 * 1024 }}
	start := time.Now()
	_, e := runDynamicTransfer(context.Background(), DynamicTransfer{Layout: layout, Workers: 4, MinimumSplit: 65536, Directory: t.TempDir(), Client: server.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	}, Commit: func(DynamicLayout) error { return nil }, Pace: pacer.wait})
	elapsed := time.Since(start)
	if e != nil || elapsed < 450*time.Millisecond || elapsed > 3*time.Second {
		t.Fatal(e, elapsed)
	}
	pacer = &dynamicRatePacer{limit: func() int64 { return 1 }}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start = time.Now()
	if e = pacer.wait(ctx, 32768); !errors.Is(e, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatal("pacecancel", e)
	}
	t.Log("4worker256KiB512KiB/s elapsed", elapsed)
}

func TestDynamicTransferRequestCapAndSerializedProgress(t *testing.T) {
	payload := bytes.Repeat([]byte("r"), 256*1024)
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 4)
	dir := t.TempDir()
	total := int64(0)
	_, e := runDynamicTransfer(context.Background(), DynamicTransfer{Layout: layout, Workers: 4, MinimumSplit: 1, MaximumRequests: 2, Directory: dir, Client: server.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	}, Commit: func(DynamicLayout) error { return nil }, Progress: func(_ string, n int64) { total += n }})
	if e == nil || hits.Load() > 2 {
		t.Fatal("uncapped", e, hits.Load())
	}
	_ = total
}
func TestDynamicTransferSealedSplitAndUnconfirmedRestartRefused(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 1024*1024)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		if strings.HasPrefix(r.Header.Get("Range"), "bytes=0-") {
			time.Sleep(30 * time.Millisecond)
		}
		http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 2)
	dir := t.TempDir()
	saved, e := sealDynamicParts(context.Background(), dir, layout)
	if e != nil {
		t.Fatal(e)
	}
	commits := 0
	c := DynamicTransfer{Layout: layout, Checkpoint: &saved, Workers: 2, MinimumSplit: 65536, Directory: dir, Client: server.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	}, Commit: func(DynamicLayout) error { t.Fatal("unsealed commit"); return nil }, SealCommit: func(next DynamicSealedLayout) error {
		commits++
		saved = next
		return verifyDynamicSeals(context.Background(), dir, next)
	}}
	result, e := runDynamicTransfer(context.Background(), c)
	if e != nil || commits == 0 {
		t.Fatal(e, commits)
	}
	c.Layout = result
	c.Checkpoint = &saved
	_, e = runDynamicTransfer(context.Background(), c)
	if e == nil {
		t.Fatal("unconfirmed later writes trusted")
	}
	confirmed, e := sealDynamicParts(context.Background(), dir, result)
	if e != nil {
		t.Fatal(e)
	}
	c.Checkpoint = &confirmed
	if _, e = runDynamicTransfer(context.Background(), c); e != nil {
		t.Fatal(e)
	}
}

func TestDynamicTransferRequestBudgetCountsRedirects(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); http.Redirect(w, r, "/redirect-again", 302) }))
	defer server.Close()
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	_, e := runDynamicTransfer(context.Background(), DynamicTransfer{Layout: layout, Workers: 1, MinimumSplit: 100, MaximumRequests: 3, Directory: t.TempDir(), Client: server.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	}, Commit: func(DynamicLayout) error { return nil }})
	if e == nil || hits.Load() != 3 {
		t.Fatal(e, hits.Load())
	}
}
