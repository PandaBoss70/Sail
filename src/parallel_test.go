package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestParallelRanges(t *testing.T) {
	data := bytes.Repeat([]byte("parallel-0123456789-"), 200000)
	var active, max, ranges int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", "\"parallel\"")
		if r.Method == "GET" {
			n := atomic.AddInt32(&active, 1)
			defer atomic.AddInt32(&active, -1)
			for {
				v := atomic.LoadInt32(&max)
				if n <= v || atomic.CompareAndSwapInt32(&max, v, n) {
					break
				}
			}
			atomic.AddInt32(&ranges, 1)
			time.Sleep(40 * time.Millisecond)
		}
		http.ServeContent(w, r, "big.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	}))
	defer s.Close()
	a := testApp(t)
	j := &Job{ID: "parallel", URL: s.URL, Name: "big.bin", Status: "downloading"}
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	got, e := os.ReadFile(f)
	if e != nil || !bytes.Equal(data, got) || j.Status != "complete" || atomic.LoadInt32(&max) < 2 || atomic.LoadInt32(&ranges) != 4 {
		t.Fatal("parallel failed", e, j.Error, j.Status, max, ranges)
	}
	t.Log("Verified four byte-range requests; peak concurrency:", max)
}
func TestParallelLyingServerFallback(t *testing.T) {
	data := bytes.Repeat([]byte("fallback"), 200000)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", "\"fallback\"")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		if r.Method != "HEAD" {
			w.Write(data)
		}
	}))
	defer s.Close()
	a := testApp(t)
	j := &Job{ID: "fall", URL: s.URL, Name: "fall.bin", Status: "downloading"}
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	got, e := os.ReadFile(f)
	if e != nil || !bytes.Equal(data, got) || j.Status != "complete" {
		t.Fatal("fallback failed", e, j.Status, j.Error)
	}
}
func TestParallelPauseResume(t *testing.T) {
	data := bytes.Repeat([]byte("resume-"), 600000)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", "\"resume\"")
		http.ServeContent(w, r, "resume.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	}))
	defer s.Close()
	a := testApp(t)
	a.state.Limit = 200000
	j := &Job{ID: "resume", URL: s.URL, Name: "resume.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	go func() { a.download(ctx, j); done <- true }()
	time.Sleep(180 * time.Millisecond)
	a.mu.Lock()
	j.Status = "paused"
	a.mu.Unlock()
	cancel()
	<-done
	if j.Status != "paused" || j.Done == 0 || j.Done >= int64(len(data)) {
		t.Fatal("pause failed", j.Status, j.Done)
	}
	a.state.Limit = 0
	j.Status = "downloading"
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	got, e := os.ReadFile(f)
	if e != nil || !bytes.Equal(data, got) || j.Status != "complete" {
		t.Fatal("resume mismatch", e, j.Error)
	}
}

func TestSixteenParallelRanges(t *testing.T) {
	data := bytes.Repeat([]byte("sixteen-01234567"), 1200000)
	var active, max, ranges int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", "\"sixteen\"")
		if r.Method == "GET" {
			n := atomic.AddInt32(&active, 1)
			defer atomic.AddInt32(&active, -1)
			for {
				v := atomic.LoadInt32(&max)
				if n <= v || atomic.CompareAndSwapInt32(&max, v, n) {
					break
				}
			}
			atomic.AddInt32(&ranges, 1)
			time.Sleep(100 * time.Millisecond)
		}
		http.ServeContent(w, r, "sixteen.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	}))
	defer s.Close()
	a := testApp(t)
	a.state.MaxConnections = 16
	j := &Job{ID: "sixteen", URL: s.URL, Name: "sixteen.bin", Status: "downloading"}
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	got, e := os.ReadFile(f)
	if e != nil || !bytes.Equal(data, got) || j.Status != "complete" || atomic.LoadInt32(&max) != 16 || atomic.LoadInt32(&ranges) != 16 {
		t.Fatal("16 range failed", e, j.Error, j.Status, max, ranges)
	}
	t.Log("Verified 16 range requests, peak concurrency", max)
}

func TestThirtyTwoParallelRanges(t *testing.T) {
	data := bytes.Repeat([]byte("thirtytwo-01234567"), 1200000)
	var active, max, ranges int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", "\"thirtytwo\"")
		if r.Method == "GET" {
			n := atomic.AddInt32(&active, 1)
			defer atomic.AddInt32(&active, -1)
			for {
				v := atomic.LoadInt32(&max)
				if n <= v || atomic.CompareAndSwapInt32(&max, v, n) {
					break
				}
			}
			atomic.AddInt32(&ranges, 1)
			time.Sleep(100 * time.Millisecond)
		}
		http.ServeContent(w, r, "thirtytwo.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	}))
	defer s.Close()
	a := testApp(t)
	a.state.MaxConnections = 32
	j := &Job{ID: "thirtytwo", URL: s.URL, Name: "thirtytwo.bin", Status: "downloading"}
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	got, e := os.ReadFile(f)
	if e != nil || !bytes.Equal(data, got) || j.Status != "complete" || atomic.LoadInt32(&max) != 32 || atomic.LoadInt32(&ranges) != 32 {
		t.Fatal("32 range failed", e, j.Error, j.Status, max, ranges)
	}
	t.Log("Verified 32 range requests, peak concurrency", max)
}

func TestParallelWithLastModifiedAndHeadRefused(t *testing.T) {
	data := bytes.Repeat([]byte("modified-0123456789-"), 200000)
	var segments, peak, active int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "HEAD" {
			w.WriteHeader(405)
			return
		}
		if r.Header.Get("Range") != "bytes=0-0" {
			n := atomic.AddInt32(&active, 1)
			defer atomic.AddInt32(&active, -1)
			for {
				v := atomic.LoadInt32(&peak)
				if n <= v || atomic.CompareAndSwapInt32(&peak, v, n) {
					break
				}
			}
			atomic.AddInt32(&segments, 1)
			time.Sleep(40 * time.Millisecond)
		}
		http.ServeContent(w, r, "m.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	}))
	defer s.Close()
	a := testApp(t)
	j := &Job{ID: "lm", URL: s.URL, Name: "m.bin", Status: "downloading"}
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	got, e := os.ReadFile(f)
	if e != nil || !bytes.Equal(data, got) || j.Status != "complete" || atomic.LoadInt32(&peak) < 2 || atomic.LoadInt32(&segments) != 4 {
		t.Fatal("Last-Modified route failed", e, j.Error, j.Status, peak, segments)
	}
}

func TestParallelLastModifiedChangesBetweenRequests(t *testing.T) {
	data := bytes.Repeat([]byte("changing-0123456789-"), 200000)
	var calls int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stamp := time.Unix(1700000000, 0)
		if r.Method != "HEAD" && r.Header.Get("Range") != "" && atomic.AddInt32(&calls, 1) > 1 {
			stamp = time.Unix(1700000500, 0) // the file was replaced after the probe
		}
		http.ServeContent(w, r, "c.bin", stamp, bytes.NewReader(data))
	}))
	defer s.Close()
	a := testApp(t)
	j := &Job{ID: "lmc", URL: s.URL, Name: "c.bin", Status: "downloading"}
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	got, e := os.ReadFile(f)
	if e != nil || !bytes.Equal(data, got) || j.Status != "complete" {
		t.Fatal("a changed file must still end as one correct whole file", e, j.Error, j.Status)
	}
}
