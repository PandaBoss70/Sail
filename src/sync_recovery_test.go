package main

import (
	"path/filepath"
	"testing"
)

func TestSyncRecoveryRejectsMismatchedOrSecretEvidence(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	j := &Job{ID: "id", URL: "https://example.test/f", Folder: folder, Name: "f", Status: "complete", Done: 5, Total: 5, SyncCaptureRequested: true}
	a.state.Jobs = []*Job{j}
	v := sailSyncVerifiedBaseline{Policy: sailSyncPolicy{Proxy: DownloadProxy{Mode: "direct"}, UserAgent: defaultManualUserAgent}, Source: j.URL, Local: sailSyncBaseline{Version: 1, Final: filepath.Join(folder, "f"), SHA256: "0000000000000000000000000000000000000000000000000000000000000000", Identity: sailSyncIdentity{ETag: `"v1"`, Size: 5}}}
	a.state.SyncEvidence = map[string]sailSyncVerifiedBaseline{"id": v}
	a.screenSyncEvidence()
	if len(a.state.SyncEvidence) != 1 {
		t.Fatal("valid structure lost")
	}
	v.Source += "?token=private"
	a.state.SyncEvidence["id"] = v
	a.screenSyncEvidence()
	if len(a.state.SyncEvidence) != 0 || j.SyncCaptureStatus != "review" {
		t.Fatal("private mismatch accepted")
	}
}

func TestSyncDroppedEvidenceClearsStaleResult(t *testing.T) {
	for _, method := range []string{"startup", "prune"} {
		a := testApp(t)
		j := &Job{ID: "id", Status: "complete", SyncCaptureRequested: true, SyncCaptureStatus: "ready", SyncCheckStatus: "candidate"}
		a.state.Jobs = []*Job{j}
		if method == "startup" {
			a.screenSyncEvidence()
		} else {
			a.pruneSyncEvidence()
		}
		if j.SyncCaptureStatus != "review" || j.SyncCheckStatus != "" {
			t.Fatal("stale check retained", method, j.SyncCaptureStatus, j.SyncCheckStatus)
		}
	}
}

func TestSyncRecoveryClearsHistoricalCheckResult(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: "id", Status: "complete", SyncCheckStatus: "unchanged"}
	a.state.Jobs = []*Job{j}
	a.screenSyncEvidence()
	if j.SyncCheckStatus != "" {
		t.Fatal("startup implied fresh check")
	}
}
