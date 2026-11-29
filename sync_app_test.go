package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestSyncAppRealOptInTransferAndPrivateEvidence(t *testing.T) {
	var heads atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Length", "5")
		w.Header().Set("Content-Type", "application/octet-stream")
		if r.Method == "HEAD" {
			heads.Add(1)
			return
		}
		w.Write([]byte("hello"))
	}))
	defer s.Close()
	a := testApp(t)
	a.state.MaxConnections = 1
	j := &Job{ID: randomID(8), URL: s.URL, Name: "file.bin", Folder: t.TempDir(), Status: "downloading", Running: true, UserAgent: "Captured/1", Proxy: DownloadProxy{Mode: "direct"}, SyncCaptureRequested: true}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	if j.Status != "complete" || j.SyncCaptureStatus != "ready" || heads.Load() != 1 || len(a.state.SyncEvidence) != 1 {
		t.Fatal(j.Status, j.Error, j.SyncCaptureStatus, heads.Load())
	}
	if syncEvidenceInStateJSON(a.syncSafeState()) {
		t.Fatal("private evidence exposed")
	}
	if !syncEvidenceInStateJSON(a.state) {
		t.Fatal("private evidence not saved")
	}
	raw, e := os.ReadFile(a.dir + "/state.json")
	if e != nil || !bytes.Contains(raw, []byte("SyncEvidence")) {
		t.Fatal("durable evidence absent", e)
	}
}
func TestSyncAppAdmissionNoGlobalMutexDuringHead(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Length", "5")
		if r.Method == "HEAD" {
			close(entered)
			<-release
			return
		}
		w.Write([]byte("hello"))
	}))
	defer s.Close()
	a := testApp(t)
	a.state.MaxConnections = 1
	j := &Job{ID: randomID(8), URL: s.URL, Name: "f", Folder: t.TempDir(), Status: "downloading", Running: true, Proxy: DownloadProxy{Mode: "direct"}, SyncCaptureRequested: true}
	a.state.Jobs = []*Job{j}
	done := make(chan struct{})
	go func() { defer close(done); a.download(context.Background(), j) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("no admission")
	}
	locked := make(chan struct{})
	go func() { a.mu.Lock(); close(locked); a.mu.Unlock() }()
	select {
	case <-locked:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("App mutex held during HEAD")
	}
	close(release)
	<-done
	if j.Status != "complete" {
		t.Fatal(j.Status, j.Error)
	}
}

func TestSyncAppOptOutNoAdmissionAndQueryIneligible(t *testing.T) {
	for _, mode := range []string{"off", "query"} {
		t.Run(mode, func(t *testing.T) {
			var heads atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "HEAD" {
					heads.Add(1)
				}
				w.Header().Set("ETag", `"v1"`)
				w.Header().Set("Content-Length", "5")
				if r.Method == "GET" {
					w.Write([]byte("hello"))
				}
			}))
			defer s.Close()
			a := testApp(t)
			a.state.MaxConnections = 1
			source := s.URL
			if mode == "query" {
				source += "?token=private"
			}
			j := &Job{ID: randomID(8), URL: source, Name: "f", Folder: t.TempDir(), Status: "downloading", Running: true, Proxy: DownloadProxy{Mode: "direct"}, SyncCaptureRequested: mode != "off"}
			a.state.Jobs = []*Job{j}
			a.download(context.Background(), j)
			expectedHeads := int32(0)
			if mode == "off" {
				expectedHeads = 1
			} // Existing parallel eligibility HEAD, not sync admission.
			if j.Status != "complete" || len(a.state.SyncEvidence) != 0 || heads.Load() != expectedHeads {
				t.Fatal(j.Status, j.Error, len(a.state.SyncEvidence), heads.Load())
			}
		})
	}
}

// Useful for private-state serialization tests without exposing evidence.
func syncEvidenceInStateJSON(s State) bool {
	raw, _ := json.Marshal(s)
	var v map[string]json.RawMessage
	json.Unmarshal(raw, &v)
	_, ok := v["SyncEvidence"]
	return ok
}

func TestSyncAppAdmissionCASAndSaveFailureKeepFile(t *testing.T) {
	for _, mode := range []string{"changed-job", "save-failure"} {
		t.Run(mode, func(t *testing.T) {
			a := testApp(t)
			a.state.MaxConnections = 1
			var j *Job
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v1"`)
				w.Header().Set("Content-Length", "5")
				if r.Method == "HEAD" {
					a.mu.Lock()
					if mode == "changed-job" {
						j.SyncCaptureRequested = false
					} else {
						a.dir = filepath.Join(a.dir, "missing", "nested")
					}
					a.mu.Unlock()
					return
				}
				w.Write([]byte("hello"))
			}))
			defer s.Close()
			j = &Job{ID: randomID(8), URL: s.URL, Name: "f", Folder: t.TempDir(), Status: "downloading", Running: true, Proxy: DownloadProxy{Mode: "direct"}, SyncCaptureRequested: true}
			a.state.Jobs = []*Job{j}
			a.download(context.Background(), j)
			if j.Status != "complete" || len(a.state.SyncEvidence) != 0 || j.SyncCaptureStatus == "ready" {
				t.Fatal("stale/failed evidence installed", j.Status, j.Error, j.SyncCaptureStatus)
			}
			final, _ := a.paths(j)
			b, e := os.ReadFile(final)
			if e != nil || string(b) != "hello" {
				t.Fatal("file lost", e)
			}
		})
	}
}

func TestSyncAppRedirectKeepsNormalDownloadAndNoEvidence(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/signed?token=private", 302)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Length", "5")
		w.Write([]byte("hello"))
	}))
	defer s.Close()
	a := testApp(t)
	j := &Job{ID: randomID(8), URL: s.URL + "/start", Name: "f", Folder: t.TempDir(), Status: "downloading", Running: true, Proxy: DownloadProxy{Mode: "direct"}, SyncCaptureRequested: true}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	if j.Status != "complete" || j.SyncCaptureStatus != "not-captured" || len(a.state.SyncEvidence) != 0 {
		t.Fatal(j.Status, j.Error, j.SyncCaptureStatus)
	}
}
func TestSyncEvidenceRemovalIsAtomic(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: "id", Status: "complete"}
	a.state.Jobs = []*Job{j}
	a.state.SyncEvidence = map[string]sailSyncVerifiedBaseline{"id": {Source: "https://example.test/private"}}
	if e := a.removeEntries("id", false); e != nil || len(a.state.SyncEvidence) != 0 {
		t.Fatal("evidence retained", e)
	}
	a.state.Jobs = []*Job{j}
	a.state.SyncEvidence = map[string]sailSyncVerifiedBaseline{"id": {Source: "https://example.test/private"}}
	a.dir = filepath.Join(a.dir, "missing")
	if e := a.removeEntries("id", false); e == nil || len(a.state.SyncEvidence) != 1 || len(a.state.Jobs) != 1 {
		t.Fatal("removal rollback failed", e)
	}
}

func TestSyncEvidencePrunedOnSaveForRemovedJob(t *testing.T) {
	a := testApp(t)
	a.state.SyncEvidence = map[string]sailSyncVerifiedBaseline{"orphan": {Source: "https://example.test/f"}}
	if e := a.save(); e != nil || len(a.state.SyncEvidence) != 0 {
		t.Fatal("orphan persisted", e)
	}
	raw, e := os.ReadFile(filepath.Join(a.dir, "state.json"))
	if e != nil || bytes.Contains(raw, []byte("orphan")) {
		t.Fatal("private orphan on disk", e)
	}
}
