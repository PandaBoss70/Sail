package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConfirmedSchedulerSplitChildrenWhileUnrelatedWorkerActive(t *testing.T) {
	payload := bytes.Repeat([]byte("v2-dynamic"), 400000)
	half := int64(len(payload)) / 2
	unrelatedStart := half
	unrelatedEnd := half + 65536 - 1
	allStarted := make(chan struct{})
	var started atomic.Int32
	childSignal := make(chan struct{})
	var childOnce sync.Once
	var unrelatedRunning, childWhileUnrelated atomic.Bool
	var requests atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var start, end int64
		fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end)
		if start == unrelatedStart && end == unrelatedEnd {
			unrelatedRunning.Store(true)
			defer unrelatedRunning.Store(false)
		}
		if end < half-1 && unrelatedRunning.Load() {
			childWhileUnrelated.Store(true)
			childOnce.Do(func() { close(childSignal) })
		}
		w.Header().Set("ETag", `"v1"`)
		rec := httptest.NewRecorder()
		rec.Header().Set("ETag", `"v1"`)
		http.ServeContent(rec, r, "a", time.Time{}, bytes.NewReader(payload))
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		body := rec.Body.Bytes()
		if started.Add(1) == 4 {
			close(allStarted)
		}
		select {
		case <-allStarted:
		case <-r.Context().Done():
			return
		}
		if start == 0 && end == half-1 { // uniquely largest target, waits for scheduler cancellation
			n := 16384
			if n > len(body) {
				n = len(body)
			}
			w.Write(body[:n])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		if start == unrelatedStart && end == unrelatedEnd {
			select {
			case <-childSignal:
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
				t.Error("split child barrier timed out")
				return
			}
		}
		w.Write(body)

	}))
	defer s.Close()
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 4)
	layout.Spans[0].Start = 0
	layout.Spans[0].End = half - 1
	layout.Spans[1].Start = unrelatedStart
	layout.Spans[1].End = unrelatedEnd
	layout.Spans[2].Start = unrelatedEnd + 1
	layout.Spans[2].End = unrelatedEnd + (int64(len(payload))-unrelatedEnd-1)/2
	layout.Spans[3].Start = layout.Spans[2].End + 1
	layout.Spans[3].End = int64(len(payload)) - 1
	if e := validateDynamicLayout(layout); e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	checkpoint := DynamicSealedLayout{Layout: layout}
	for _, span := range layout.Spans {
		checkpoint.Parts = append(checkpoint.Parts, DynamicPartSeal{ID: span.ID, SHA256: emptyDynamicDigest()})
	}
	commits := 0
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, e := runConfirmedDynamic(ctx, confirmedDynamicConfig{Checkpoint: checkpoint, Workers: 4, MinimumSplit: 65536, Directory: dir, Client: s.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", s.URL, nil)
	}, Commit: func(DynamicSealedLayout) error { commits++; return nil }})
	if e != nil {
		t.Fatal(e)
	}
	if !childWhileUnrelated.Load() {
		t.Fatal("freed worker never downloaded split child while unrelated worker active", requests.Load())
	}
	if e = verifyDynamicSeals(context.Background(), dir, result); e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(dir, "assembled")
	if e = assembleDynamicTransfer(context.Background(), dir, target, result.Layout); e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(target)
	if !bytes.Equal(got, payload) {
		t.Fatal("payload mismatch")
	}
	t.Log("requests", requests.Load(), "spans", len(result.Layout.Spans), "commits", commits)
}
