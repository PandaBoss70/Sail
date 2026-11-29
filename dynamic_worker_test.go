package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestConfirmedDynamicWorkerIncrementalSealAndResume(t *testing.T) {
	payload := bytes.Repeat([]byte("incremental"), 50000)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 1)
	dir := t.TempDir()
	initial := DynamicPartSeal{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}
	worker, e := openConfirmedDynamicWorker(context.Background(), dir, layout, 0, initial)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	request, _ := http.NewRequest("GET", server.URL, nil)
	calls := 0
	seal, e := worker.download(ctx, server.Client(), request, func(context.Context, int) error {
		calls++
		if calls == 3 {
			cancel()
			return context.Canceled
		}
		return nil
	})
	worker.close()
	if e == nil || seal.Size == 0 || seal.Size >= layout.Total {
		t.Fatal(e, seal)
	}
	digest, n, e := fileDigest(context.Background(), dynamicPartPath(dir, seal.ID))
	if e != nil || digest != seal.SHA256 || n != seal.Size {
		t.Fatal("incremental prefix hash", e)
	}
	worker, e = openConfirmedDynamicWorker(context.Background(), dir, layout, 0, seal)
	if e != nil {
		t.Fatal(e)
	}
	seal, e = worker.download(context.Background(), server.Client(), request, nil)
	worker.close()
	if e != nil || seal.Size != layout.Total {
		t.Fatal(e, seal)
	}
	digest, n, e = fileDigest(context.Background(), dynamicPartPath(dir, seal.ID))
	if e != nil || digest != seal.SHA256 || n != int64(len(payload)) {
		t.Fatal("incremental complete hash", e)
	}
	got, _ := os.ReadFile(dynamicPartPath(dir, seal.ID))
	if !bytes.Equal(got, payload) {
		t.Fatal("bytes")
	}
}
func TestConfirmedDynamicWorkerRejectsUnconfirmedTail(t *testing.T) {
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	dir := t.TempDir()
	seal := DynamicPartSeal{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}
	os.WriteFile(dynamicPartPath(dir, seal.ID), []byte("tail"), 0600)
	if _, e := openConfirmedDynamicWorker(context.Background(), dir, layout, 0, seal); e == nil {
		t.Fatal("tail accepted")
	}
}

func TestConfirmedWorkerPeriodicSyncedCheckpointAndCommitFailure(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 512*1024)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
	}))
	defer s.Close()
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 1)
	dir := t.TempDir()
	worker, e := openConfirmedDynamicWorker(context.Background(), dir, layout, 0, DynamicPartSeal{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()})
	if e != nil {
		t.Fatal(e)
	}
	defer worker.close()
	request, _ := http.NewRequest("GET", s.URL, nil)
	calls := 0
	_, e = worker.downloadWithCheckpoints(context.Background(), s.Client(), request, func(context.Context, int) error { time.Sleep(275 * time.Millisecond); return nil }, func(seal DynamicPartSeal) error {
		calls++
		digest, n, e := fileDigest(context.Background(), dynamicPartPath(dir, seal.ID))
		if e != nil || digest != seal.SHA256 || n != seal.Size {
			t.Fatal("checkpoint not synced hash", e)
		}
		if calls == 2 {
			return errors.New("commit failed")
		}
		return nil
	}, 65536)
	if e == nil || calls != 2 {
		t.Fatal(e, calls)
	}
}

func TestConfirmedWorkerPreservesHTTPStatusForRetryPolicy(t *testing.T) {
	for _, status := range []int{403, 429, 500, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "7")
				w.WriteHeader(status)
			}))
			defer server.Close()
			layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
			worker, e := openConfirmedDynamicWorker(context.Background(), t.TempDir(), layout, 0, DynamicPartSeal{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()})
			if e != nil {
				t.Fatal(e)
			}
			defer worker.close()
			request, _ := http.NewRequest("GET", server.URL, nil)
			_, e = worker.download(context.Background(), server.Client(), request, nil)
			var returned dynamicHTTPStatusError
			if !errors.As(e, &returned) || returned.Status != status || returned.RetryAfter != "7" || returned.transient() != (status != 403) {
				t.Fatal(e, returned)
			}
		})
	}
}
