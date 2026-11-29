package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheckpointedDynamicCancelSealsAndRestarts(t *testing.T) {
	payload := bytes.Repeat([]byte("checkpoint"), 50000)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
	}))
	defer s.Close()
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 2)
	dir := t.TempDir()
	saved, e := sealDynamicParts(context.Background(), dir, layout)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var n atomic.Int64
	c := DynamicTransfer{Layout: layout, Checkpoint: &saved, Workers: 2, MinimumSplit: 65536, Directory: dir, Client: s.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", s.URL, nil)
	}, Commit: func(DynamicLayout) error { return errors.New("unsealed commit forbidden") }, SealCommit: func(next DynamicSealedLayout) error { saved = next; return nil }, Progress: func(_ string, delta int64) {
		if n.Add(delta) > 50000 {
			cancel()
		}
	}}
	result, e := runCheckpointedDynamicTransfer(ctx, c)
	if !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if e = verifyDynamicSeals(context.Background(), dir, result); e != nil {
		t.Fatal(e)
	}
	c.Layout = result.Layout
	c.Checkpoint = &result
	c.Progress = nil
	result, e = runCheckpointedDynamicTransfer(context.Background(), c)
	if e != nil {
		t.Fatal(e)
	}
	if e = verifyDynamicSeals(context.Background(), dir, result); e != nil {
		t.Fatal(e)
	}
	path := dynamicPartPath(dir, result.Layout.Spans[0].ID)
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	f.Write([]byte("tail"))
	f.Close()
	c.Layout = result.Layout
	c.Checkpoint = &result
	if _, e = runCheckpointedDynamicTransfer(context.Background(), c); e == nil {
		t.Fatal("unsealed tail accepted")
	}
}

func TestLegacyDynamicPathRejectsRetryHistory(t *testing.T) {
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	checkpoint := DynamicSealedLayout{Layout: layout, RetryCounts: map[string]int{layout.Spans[0].ID: 1}, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}}}
	c := DynamicTransfer{Layout: layout, Checkpoint: &checkpoint}
	if _, e := runDynamicTransfer(context.Background(), c); e == nil {
		t.Fatal("legacy engine lost retry history")
	}
	if _, e := runCheckpointedDynamicTransfer(context.Background(), c); e == nil {
		t.Fatal("legacy wrapper lost retry history")
	}
}
