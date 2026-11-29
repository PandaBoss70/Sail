package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncCandidateAppStageRetainsOriginalAndNeverQueues(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"new"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", "5")
		if r.Method == "GET" {
			w.Write([]byte("hello"))
		}
	}))
	defer server.Close()
	a := testApp(t)
	folder := t.TempDir()
	old := filepath.Join(folder, "original.bin")
	os.WriteFile(old, []byte("old"), 0600)
	sum, n, _ := fileDigest(context.Background(), old)
	j := &Job{ID: "member", URL: server.URL, Folder: folder, Name: "original.bin", Status: "complete", Done: n, Total: n, SyncCaptureRequested: true, SyncCaptureStatus: "ready", SyncCheckStatus: "candidate"}
	b := sailSyncVerifiedBaseline{Source: server.URL, Policy: sailSyncPolicy{Proxy: DownloadProxy{Mode: "direct"}, UserAgent: "Captured/1"}, Local: sailSyncBaseline{Version: 1, Final: old, SHA256: sum, Identity: sailSyncIdentity{ETag: `"old"`, Size: n}}, Representation: sailSyncRepresentation{MediaType: "application/octet-stream"}}
	a.state.Jobs = []*Job{j}
	a.state.SyncEvidence = map[string]sailSyncVerifiedBaseline{j.ID: b}
	token := syncMemberToken(j, b)
	out, e := a.stageSyncCandidate(context.Background(), j.ID, token)
	if e != nil || out.Status != "verified-bytes-needs-review" || out.Size != 5 {
		t.Fatal(out, e)
	}
	inventory, err := a.retainedSyncCandidates(context.Background())
	if err != nil || len(inventory) != 1 || inventory[0].Status != "retained-bytes-needs-fresh-review" {
		t.Fatal(inventory, err)
	}
	data, e := os.ReadFile(filepath.Join(out.Directory, "candidate.data"))
	if e != nil || string(data) != "hello" {
		t.Fatal(e)
	}
	stageRoot, err := os.OpenRoot(out.Directory)
	if err != nil {
		t.Fatal(err)
	}
	record, err := readSyncCandidatePublicationRecord(stageRoot, out.ID)
	stageRoot.Close()
	if err != nil {
		t.Fatal(err)
	}
	destination := t.TempDir()
	published, err := a.publishSeparateSyncCandidate(context.Background(), out.ID, settingsToken(record), destination, "separate.bin")
	if err != nil || published.Size != 5 {
		t.Fatal(published, err)
	}
	originalName := j.Name
	j.Name = "renamed.bin"
	if _, changedErr := a.publishSeparateSyncCandidate(context.Background(), out.ID, settingsToken(record), destination, "other.bin"); changedErr == nil {
		t.Fatal("staging member change allowed publication")
	}
	j.Name = originalName
	copies, err := a.inspectSyncCandidateCopies(context.Background())
	if err != nil || len(copies) != 1 || copies[0].Status != "copy-visible-hash-matches" {
		t.Fatal(copies, err)
	}
	// Tracking survives independently, but the retained stage stays discardable.
	discard, err := a.reviewSyncCandidateDiscard(context.Background(), out.ID)
	if err != nil || discard.Files != 3 {
		t.Fatal(discard, err)
	}
	if err = a.forgetSyncCandidateCopy(context.Background(), copies[0].ID, copies[0].Token, copies[0].ID); err != nil {
		t.Fatal(err)
	}
	newBytes, err := os.ReadFile(filepath.Join(destination, "separate.bin"))
	if err != nil || string(newBytes) != "hello" {
		t.Fatal(err)
	}
	if _, err = a.publishSeparateSyncCandidate(context.Background(), out.ID, settingsToken(record), destination, "separate.bin"); err == nil {
		t.Fatal("overwrote destination")
	}
	os.Truncate(filepath.Join(out.Directory, "candidate.data"), 1)
	inventory, err = a.retainedSyncCandidates(context.Background())
	if err != nil || len(inventory) != 1 || inventory[0].Status != "retained-unknown" || inventory[0].Size != -1 {
		t.Fatal("truncated stage trusted", inventory, err)
	}
	data, _ = os.ReadFile(old)
	if string(data) != "old" || len(a.state.Jobs) != 1 || j.Status != "complete" || a.quotaExternalOperations != 0 || len(a.syncChecks) != 0 {
		t.Fatal("original/queue/lifecycle changed")
	}
	if _, e = a.stageSyncCandidate(context.Background(), j.ID, token); e == nil {
		t.Fatal("consumed action reused")
	}
	// A broken enabled quota must stop before allocating or sending.
	j.SyncCheckStatus = "candidate"
	a.state.DownloadQuota = &downloadQuotaPolicy{Enabled: true, ID: "invalid"}
	if _, e = a.stageSyncCandidate(context.Background(), j.ID, syncMemberToken(j, b)); e == nil {
		t.Fatal("quota bypass")
	}
}

func TestSyncCandidateAppCanceledPartialRetainedNeverVerified(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"new"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", "100")
		if r.Method == "GET" {
			w.Write([]byte("partial"))
			w.(http.Flusher).Flush()
			close(started)
			<-r.Context().Done()
		}
	}))
	defer server.Close()
	a := testApp(t)
	folder := t.TempDir()
	old := filepath.Join(folder, "original.bin")
	os.WriteFile(old, []byte("old"), 0600)
	sum, n, _ := fileDigest(context.Background(), old)
	j := &Job{ID: "member", URL: server.URL, Folder: folder, Name: "original.bin", Status: "complete", Done: n, Total: n, SyncCaptureRequested: true, SyncCaptureStatus: "ready", SyncCheckStatus: "candidate"}
	b := sailSyncVerifiedBaseline{Source: server.URL, Policy: sailSyncPolicy{Proxy: DownloadProxy{Mode: "direct"}, UserAgent: "Captured/1"}, Local: sailSyncBaseline{Version: 1, Final: old, SHA256: sum, Identity: sailSyncIdentity{ETag: `"old"`, Size: n}}, Representation: sailSyncRepresentation{MediaType: "application/octet-stream"}}
	a.state.Jobs = []*Job{j}
	a.state.SyncEvidence = map[string]sailSyncVerifiedBaseline{j.ID: b}
	type outcome struct {
		stage sailSyncCandidateStage
		err   error
	}
	done := make(chan outcome, 1)
	go func() {
		stage, e := a.stageSyncCandidate(context.Background(), j.ID, syncMemberToken(j, b))
		done <- outcome{stage, e}
	}()
	<-started
	a.mu.Lock()
	cancel := a.syncChecks[j.ID]
	if a.quotaExternalOperations != 1 {
		t.Error("missing quota guard")
	}
	a.mu.Unlock()
	if cancel == nil {
		t.Fatal("no cancel registration")
	}
	cancel()
	result := <-done
	if result.err == nil || result.stage.Status != "failed-retained" {
		t.Fatal(result)
	}
	if _, e := os.Stat(filepath.Join(result.stage.Directory, "verified-bytes-needs-review.json")); !os.IsNotExist(e) {
		t.Fatal("partial promoted")
	}
	if _, e := os.Stat(filepath.Join(result.stage.Directory, "failed-retained.json")); e != nil {
		t.Fatal(e)
	}
	bytes, e := os.ReadFile(old)
	if e != nil || string(bytes) != "old" || a.quotaExternalOperations != 0 || len(a.syncChecks) != 0 || j.Status != "complete" {
		t.Fatal("cancel lifecycle")
	}
}

func TestSyncCandidateInventoryDoesNotTrustUnknownOrInterruptedStage(t *testing.T) {
	a := testApp(t)
	name := "sync-candidate-stage-" + strings.Repeat("a", 32)
	os.Mkdir(filepath.Join(a.dir, name), 0700)
	os.WriteFile(filepath.Join(a.dir, name, "verified-bytes-needs-review.json"), []byte(`{"Version":1,"Status":"verified-bytes-needs-review"}`), 0600)
	out, e := a.retainedSyncCandidates(context.Background())
	if e != nil || len(out) != 1 || out[0].Status != "retained-unknown" {
		t.Fatal(out, e)
	}
}

func TestSyncCandidateReviewedEndToEndAndDriftBeforeGET(t *testing.T) {
	etag := `"new"`
	gets := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", etag)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", "5")
		if r.Method == "GET" {
			gets++
			w.Write([]byte("hello"))
		}
	}))
	defer server.Close()
	a := testApp(t)
	defer a.syncCandidateReviews.clear()
	folder := t.TempDir()
	old := filepath.Join(folder, "original.bin")
	os.WriteFile(old, []byte("old"), 0600)
	sum, n, _ := fileDigest(context.Background(), old)
	j := &Job{ID: "member", URL: server.URL, Folder: folder, Name: "original.bin", Status: "complete", Done: n, Total: n, SyncCaptureRequested: true, SyncCaptureStatus: "ready", SyncCheckStatus: "candidate"}
	b := sailSyncVerifiedBaseline{Source: server.URL, Policy: sailSyncPolicy{Proxy: DownloadProxy{Mode: "direct"}, UserAgent: "Captured/1"}, Local: sailSyncBaseline{Version: 1, Final: old, SHA256: sum, Identity: sailSyncIdentity{ETag: `"old"`, Size: n}}, Representation: sailSyncRepresentation{MediaType: "application/octet-stream"}}
	a.state.Jobs = []*Job{j}
	a.state.SyncEvidence = map[string]sailSyncVerifiedBaseline{j.ID: b}
	review, e := a.prepareSyncCandidate(context.Background(), j.ID, syncMemberToken(j, b))
	if e != nil || review.Size != 5 || gets != 0 {
		t.Fatal(review, e, gets)
	}
	etag = `"newer"`
	out, e := a.runReviewedSyncCandidate(context.Background(), review.Token)
	if e == nil || out.Status != "failed-retained" || gets != 0 {
		t.Fatal("drift downloaded", out, e, gets)
	}
	if _, e = a.runReviewedSyncCandidate(context.Background(), review.Token); e == nil {
		t.Fatal("oneuse token reused")
	}
	j.SyncCheckStatus = "candidate"
	review, e = a.prepareSyncCandidate(context.Background(), j.ID, syncMemberToken(j, b))
	if e != nil {
		t.Fatal(e)
	}
	out, e = a.runReviewedSyncCandidate(context.Background(), review.Token)
	if e != nil || out.Status != "verified-bytes-needs-review" || gets != 1 {
		t.Fatal(out, e, gets)
	}
}
