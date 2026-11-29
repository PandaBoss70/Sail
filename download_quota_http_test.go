package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDownloadQuotaHTTPRealSharedWaitResumeExact(t *testing.T) {
	payload := bytes.Repeat([]byte("q"), 35)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Content-Length", "35"); w.Write(payload) }))
	defer server.Close()
	record := quotaRecord()
	record.Bytes = 25
	record.PeriodSeconds = 1
	record.WindowStart = time.Now().Unix()
	var mu sync.Mutex
	windows := map[int64]int64{}
	q, _ := newDownloadQuotaCore(record, func(r downloadQuotaRecord) error {
		mu.Lock()
		defer mu.Unlock()
		if r.Charged > r.Bytes {
			t.Error("over budget", r)
		}
		if r.Charged > windows[r.WindowStart] {
			windows[r.WindowStart] = r.Charged
		}
		return nil
	})
	var waited atomic.Int32
	client := &http.Client{Transport: downloadQuotaTransport{Base: server.Client().Transport, Quota: q, Waiting: func(wait bool) {
		if wait {
			waited.Add(1)
		}
	}}}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			response, e := client.Get(server.URL)
			if e != nil {
				t.Error(e)
				return
			}
			defer response.Body.Close()
			body, e := io.ReadAll(response.Body)
			if e != nil || !bytes.Equal(body, payload) {
				t.Error("quota transfer mismatch", len(body), e)
			}
		}()
	}
	wg.Wait()
	if waited.Load() == 0 || len(windows) < 3 {
		t.Fatal("not shared or no wait", waited.Load(), windows)
	}
}
func TestDownloadQuotaHTTPCancelAndCloseWhileWaiting(t *testing.T) {
	for _, mode := range []string{"cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			record := quotaRecord()
			record.WindowStart = time.Now().Unix()
			record.Charged = record.Bytes
			q, _ := newDownloadQuotaCore(record, func(downloadQuotaRecord) error { return nil })
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			waiting := make(chan struct{}, 1)
			body := &downloadQuotaBody{source: io.NopCloser(bytes.NewReader([]byte("x"))), ctx: ctx, quota: q, remaining: 1, closed: make(chan struct{}), waiting: func(wait bool) {
				if wait {
					select {
					case waiting <- struct{}{}:
					default:
					}
				}
			}}
			done := make(chan error, 1)
			go func() { _, e := body.Read(make([]byte, 1)); done <- e }()
			<-waiting
			if mode == "cancel" {
				cancel()
			} else {
				body.Close()
			}
			select {
			case e := <-done:
				if mode == "cancel" && !errors.Is(e, context.Canceled) || mode == "close" && !errors.Is(e, io.ErrClosedPipe) {
					t.Fatal(e)
				}
			case <-time.After(time.Second):
				t.Fatal("quota wait stuck")
			}
		})
	}
}
func TestDownloadQuotaHTTPRefundWakesWaiterAndFailureWakesWaiter(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "refund", true: "failure"}[fail], func(t *testing.T) {
			record := quotaRecord()
			record.WindowStart = time.Now().Unix()
			calls := 0
			q, _ := newDownloadQuotaCore(record, func(downloadQuotaRecord) error {
				calls++
				if fail && calls == 2 {
					return errors.New("save failed")
				}
				return nil
			})
			ticket, _, _ := q.reserve(time.Now(), record.Bytes)
			waiting := make(chan struct{}, 1)
			body := &downloadQuotaBody{source: io.NopCloser(bytes.NewReader([]byte("x"))), ctx: context.Background(), quota: q, remaining: 1, closed: make(chan struct{}), waiting: func(wait bool) {
				if wait {
					select {
					case waiting <- struct{}{}:
					default:
					}
				}
			}}
			defer body.Close()
			done := make(chan error, 1)
			go func() { _, e := body.Read(make([]byte, 1)); done <- e }()
			<-waiting
			e := q.finish(ticket, 0)
			if (e != nil) != fail {
				t.Fatal(e)
			}
			select {
			case e := <-done:
				if (e != nil) != fail {
					t.Fatal(e)
				}
			case <-time.After(time.Second):
				t.Fatal("refund/failure did not wake waiter")
			}
		})
	}
}
func TestDownloadQuotaHTTPHeadDoesNotSpendBudget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Content-Length", "9") }))
	defer server.Close()
	record := quotaRecord()
	record.WindowStart = time.Now().Unix()
	q, _ := newDownloadQuotaCore(record, func(downloadQuotaRecord) error { return errors.New("unexpected spend") })
	client := &http.Client{Transport: downloadQuotaTransport{Base: server.Client().Transport, Quota: q}}
	response, e := client.Head(server.URL)
	if e != nil {
		t.Fatal(e)
	}
	response.Body.Close()
	if q.snapshot().Charged != 0 {
		t.Fatal("HEAD charged")
	}
}

type quotaPanicReader struct{}

func (quotaPanicReader) Read([]byte) (int, error) { panic("reader panic fixture") }
func (quotaPanicReader) Close() error             { return nil }
func TestDownloadQuotaHTTPPanicKeepsChargeReleasesTicket(t *testing.T) {
	record := quotaRecord()
	record.WindowStart = time.Now().Unix()
	q, _ := newDownloadQuotaCore(record, func(downloadQuotaRecord) error { return nil })
	body := &downloadQuotaBody{source: quotaPanicReader{}, ctx: context.Background(), quota: q, remaining: 10, closed: make(chan struct{})}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("fixture did not panic")
			}
		}()
		body.Read(make([]byte, 10))
	}()
	if len(q.pending) != 0 || q.snapshot().Charged != 10 {
		t.Fatal("panic leaked or refunded uncertain bytes", len(q.pending), q.snapshot())
	}
}
func TestDownloadQuotaHTTPRealDurableThroughput(t *testing.T) {
	payload := bytes.Repeat([]byte("s"), 8*1024*1024)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "8388608")
		w.Write(payload)
	}))
	defer server.Close()
	record := quotaRecord()
	record.WindowStart = time.Now().Unix()
	record.Bytes = 32 * 1024 * 1024
	path := filepath.Join(t.TempDir(), "quota.json")
	if e := saveDownloadQuotaLedger(path, record); e != nil {
		t.Fatal(e)
	}
	q, release, e := openDownloadQuotaLedger(path)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	client := &http.Client{Transport: downloadQuotaTransport{Base: server.Client().Transport, Quota: q}}
	start := time.Now()
	response, e := client.Get(server.URL)
	if e != nil {
		t.Fatal(e)
	}
	body, e := io.ReadAll(response.Body)
	response.Body.Close()
	if e != nil || !bytes.Equal(body, payload) || q.snapshot().Charged != int64(len(payload)) {
		t.Fatal(len(body), e, q.snapshot())
	}
	t.Logf("durable 8MiB body, 32KiB reservation cap: %s, %.1f MiB/s", time.Since(start), 8/time.Since(start).Seconds())
}

func TestDownloadQuotaHTTPDecodedRedirectAndErrorBodies(t *testing.T) {
	payload := bytes.Repeat([]byte("decoded-data"), 1000)
	var encoded bytes.Buffer
	zipper := gzip.NewWriter(&encoded)
	zipper.Write(payload)
	zipper.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gzip":
			w.Header().Set("Content-Encoding", "gzip")
			w.Write(encoded.Bytes())
		case "/redirect":
			w.Header().Set("Location", "/error")
			w.WriteHeader(302)
			w.Write([]byte("redirect-body"))
		case "/error":
			w.WriteHeader(503)
			w.Write([]byte("error-body"))
		}
	}))
	defer server.Close()
	record := quotaRecord()
	record.Bytes = 100000
	record.WindowStart = time.Now().Unix()
	q, _ := newDownloadQuotaCore(record, func(downloadQuotaRecord) error { return nil })
	client := &http.Client{Transport: downloadQuotaTransport{Base: server.Client().Transport, Quota: q}}
	response, e := client.Get(server.URL + "/gzip")
	if e != nil {
		t.Fatal(e)
	}
	body, e := io.ReadAll(response.Body)
	response.Body.Close()
	if e != nil || !bytes.Equal(body, payload) || q.snapshot().Charged != int64(len(payload)) {
		t.Fatal("decoded accounting", len(body), e, q.snapshot())
	}
	response, e = client.Get(server.URL + "/redirect")
	if e != nil {
		t.Fatal(e)
	}
	body, e = io.ReadAll(response.Body)
	response.Body.Close()
	expected := int64(len(payload) + len("redirect-body") + len("error-body"))
	if e != nil || response.StatusCode != 503 || string(body) != "error-body" || q.snapshot().Charged != expected {
		t.Fatal("redirect/error accounting", response.StatusCode, string(body), e, q.snapshot(), expected)
	}
}

func TestDownloadQuotaHTTPConcurrentCloseDoesNotStrandOtherJob(t *testing.T) {
	payload := bytes.Repeat([]byte("c"), 9000)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "9000")
		w.Write(payload)
	}))
	defer server.Close()
	record := quotaRecord()
	record.Bytes = 4096
	record.PeriodSeconds = 1
	record.WindowStart = time.Now().Unix()
	q, _ := newDownloadQuotaCore(record, func(downloadQuotaRecord) error { return nil })
	client := &http.Client{Transport: downloadQuotaTransport{Base: server.Client().Transport, Quota: q}}
	first, e := client.Get(server.URL)
	if e != nil {
		t.Fatal(e)
	}
	second, e := client.Get(server.URL)
	if e != nil {
		t.Fatal(e)
	}
	buffer := make([]byte, 4096)
	if n, e := io.ReadFull(first.Body, buffer); e != nil || n != 4096 {
		t.Fatal(n, e)
	}
	done := make(chan error, 1)
	go func() {
		body, e := io.ReadAll(second.Body)
		if e == nil && !bytes.Equal(body, payload) {
			e = errors.New("other job body mismatch")
		}
		second.Body.Close()
		done <- e
	}()
	closed := make(chan error, 1)
	go func() { _, e := first.Body.Read(buffer); closed <- e }()
	time.Sleep(10 * time.Millisecond)
	first.Body.Close()
	select {
	case e := <-closed:
		if !errors.Is(e, io.ErrClosedPipe) {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("closed job stuck")
	}
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("other job stranded by close")
	}
}
