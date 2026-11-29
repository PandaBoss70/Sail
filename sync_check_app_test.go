package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestSyncExplicitCheckServerClaimOnlyAndNoMutation(t *testing.T) {
	var changed atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tag := `"v1"`
		if changed.Load() {
			tag = `"v2"`
		}
		w.Header().Set("ETag", tag)
		w.Header().Set("Content-Length", "5")
		w.Header().Set("Content-Type", "application/octet-stream")
		if r.Method == "GET" {
			w.Write([]byte("hello"))
		}
	}))
	defer s.Close()
	a := testApp(t)
	j := &Job{ID: randomID(8), URL: s.URL, Name: "f", Folder: t.TempDir(), Status: "downloading", Running: true, Proxy: DownloadProxy{Mode: "direct"}, SyncCaptureRequested: true}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	if j.SyncCaptureStatus != "ready" {
		t.Fatal(j.SyncCaptureStatus)
	}
	b := a.state.SyncEvidence[j.ID]
	token := settingsToken(b)
	if e := a.checkSyncMember(context.Background(), j.ID, token); e != nil || j.SyncCheckStatus != "unchanged" {
		t.Fatal(j.SyncCheckStatus, e)
	}
	changed.Store(true)
	if e := a.checkSyncMember(context.Background(), j.ID, token); e != nil || j.SyncCheckStatus != "candidate" {
		t.Fatal(j.SyncCheckStatus, e)
	}
	if settingsToken(a.state.SyncEvidence[j.ID]) != token {
		t.Fatal("check changed baseline")
	}
	if e := a.checkSyncMember(context.Background(), j.ID, "stale"); e == nil {
		t.Fatal("stale review accepted")
	}
}

func TestSyncExplicitCheckDropsChangedLocalWithoutNetwork(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	path := filepath.Join(folder, "f")
	os.WriteFile(path, []byte("hello"), 0600)
	sum, n, _ := fileDigest(context.Background(), path)
	j := &Job{ID: "id", URL: "https://example.invalid/f", Name: "f", Folder: folder, Status: "complete", Done: n, Total: n, SyncCaptureRequested: true}
	a.state.Jobs = []*Job{j}
	b := sailSyncVerifiedBaseline{Source: j.URL, Policy: sailSyncPolicy{Proxy: DownloadProxy{Mode: "direct"}}, Local: sailSyncBaseline{Version: 1, Final: path, SHA256: sum, Identity: sailSyncIdentity{ETag: `"v1"`, Size: n}}}
	a.state.SyncEvidence = map[string]sailSyncVerifiedBaseline{"id": b}
	os.WriteFile(path, []byte("other"), 0600)
	if e := a.checkSyncMember(context.Background(), "id", settingsToken(b)); e != nil || len(a.state.SyncEvidence) != 0 || j.SyncCaptureStatus != "review" {
		t.Fatal("local drift retained", e)
	}
}

func TestSyncCheckRegisteredCancelKeepsCompletedFile(t *testing.T) {
	var stall atomic.Bool
	entered := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stall.Load() {
			close(entered)
			<-r.Context().Done()
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Length", "5")
		w.Header().Set("Content-Type", "application/octet-stream")
		if r.Method == "GET" {
			w.Write([]byte("hello"))
		}
	}))
	defer s.Close()
	a := testApp(t)
	j := &Job{ID: randomID(8), URL: s.URL, Name: "f", Folder: t.TempDir(), Status: "downloading", Running: true, Proxy: DownloadProxy{Mode: "direct"}, SyncCaptureRequested: true}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	stall.Store(true)
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.checkSyncMember(context.Background(), j.ID, settingsToken(a.state.SyncEvidence[j.ID]))
	}()
	<-entered
	a.mu.Lock()
	cancel := a.syncChecks[j.ID]
	a.mu.Unlock()
	if cancel == nil {
		t.Fatal("check not registered")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancel blocked")
	}
	if j.Status != "complete" || j.SyncCheckStatus != "canceled" {
		t.Fatal(j.Status, j.SyncCheckStatus)
	}
	p, _ := a.paths(j)
	b, e := os.ReadFile(p)
	if e != nil || string(b) != "hello" {
		t.Fatal("completed file changed")
	}
}

func TestSyncCheckCancelRegistrationBlocksOverlap(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	j := &Job{ID: "id", URL: "https://example.test/f", Name: "f", Folder: folder, Status: "complete", Done: 5, Total: 5, SyncCaptureRequested: true, SyncCheckStatus: "canceled"}
	b := sailSyncVerifiedBaseline{Source: j.URL, Local: sailSyncBaseline{Final: filepath.Join(folder, "f"), Identity: sailSyncIdentity{Size: 5}}}
	a.state.Jobs = []*Job{j}
	a.state.SyncEvidence = map[string]sailSyncVerifiedBaseline{"id": b}
	a.syncChecks = map[string]context.CancelFunc{"id": func() {}}
	if e := a.checkSyncMember(context.Background(), "id", settingsToken(b)); e == nil {
		t.Fatal("overlap during cancellation permitted")
	}
	if a.syncChecks["id"] == nil {
		t.Fatal("existing cancellation registration removed")
	}
}
