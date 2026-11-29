package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func jobByRequest(a *App, req string) *Job {
	for _, j := range a.state.Jobs {
		if j.RequestID == req {
			return j
		}
	}
	return nil
}

func TestStartDialogSettingPersistsAndRejectsMissingChoice(t *testing.T) {
	a := testApp(t)
	if a.state.SkipStartDialog {
		t.Fatal("default must keep showing the dialog")
	}
	if w := repairRequest(t, a, "start-dialog", map[string]interface{}{}); w.Code != 400 || a.state.SkipStartDialog {
		t.Fatal("missing choice accepted", w.Code)
	}
	if w := repairRequest(t, a, "start-dialog", map[string]interface{}{"SkipStartDialog": true}); w.Code != 200 || !a.state.SkipStartDialog {
		t.Fatal(w.Code, w.Body.String())
	}
	if b, e := newApp(a.dir); e != nil || !b.state.SkipStartDialog {
		t.Fatal("not persisted", e)
	}
	a.state.SkipStartDialog = true
	p := a.portableSettingsSnapshot()
	if !p.Preferences.SkipStartDialog {
		t.Fatal("not in the portable export")
	}
}

func TestStartDialogOffStartsBrowserDownloadsAndFallsBackOnConflict(t *testing.T) {
	a := testApp(t)
	a.state.Folder = t.TempDir()
	a.state.SkipStartDialog = true
	w := httptest.NewRecorder()
	a.prepareDownload(w, "https://example.com/files/a.bin", "a.bin", "browser-one")
	j := jobByRequest(a, "browser-one")
	if w.Code != 200 || j == nil || j.Status != "queued" || j.Decision != "accepted" {
		t.Fatal("browser download did not start:", w.Code, j)
	}
	// The destination already exists: the safe fallback is the normal pending review, nothing overwritten.
	if e := os.WriteFile(filepath.Join(a.nextDownloadFolder(), "b.bin"), []byte("keep"), 0o600); e != nil {
		t.Fatal(e)
	}
	w = httptest.NewRecorder()
	a.prepareDownload(w, "https://example.com/files/b.bin", "b.bin", "browser-two")
	k := jobByRequest(a, "browser-two")
	if k == nil || k.Status != "pending" {
		t.Fatal("a name conflict must stay pending for review:", k)
	}
	if b, _ := os.ReadFile(filepath.Join(a.nextDownloadFolder(), "b.bin")); string(b) != "keep" {
		t.Fatal("existing file changed")
	}
	// Same name already in the list: also review.
	w = httptest.NewRecorder()
	a.prepareDownload(w, "https://example.com/other/a.bin", "a.bin", "browser-three")
	if m := jobByRequest(a, "browser-three"); m == nil || m.Status != "pending" {
		t.Fatal("a name already in the list must stay pending:", m)
	}
}

func TestStartDialogOffDoesNotAffectManualOrDefault(t *testing.T) {
	a := testApp(t)
	a.state.Folder = t.TempDir()
	// Setting off (the default): browser downloads wait for review.
	w := httptest.NewRecorder()
	a.prepareDownload(w, "https://example.com/files/c.bin", "c.bin", "browser-def")
	if j := jobByRequest(a, "browser-def"); j == nil || j.Status != "pending" {
		t.Fatal("default must show the review:", j)
	}
	// Setting on: a typed or command-line add (no browser request id) still reviews.
	a.state.SkipStartDialog = true
	w = httptest.NewRecorder()
	a.prepareDownloadCredential(w, "https://example.com/files/d.bin", "d.bin", "", nil, true, "", "", "", "")
	found := false
	for _, j := range a.state.Jobs {
		if j.Name == "d.bin" {
			found = true
			if j.Status != "pending" {
				t.Fatal("a manual add must stay in review:", j.Status)
			}
		}
	}
	if !found {
		t.Fatal("job missing")
	}
}

func TestStartDialogOffNeverUnpausesOrStartsAStoppedQueue(t *testing.T) {
	a := testApp(t)
	a.state.Folder = t.TempDir()
	a.state.SkipStartDialog = true
	a.state.QueuePaused = true
	w := httptest.NewRecorder()
	a.prepareDownload(w, "https://example.com/files/p.bin", "p.bin", "browser-paused")
	j := jobByRequest(a, "browser-paused")
	if j == nil || j.Status != "pending" || !a.state.QueuePaused {
		t.Fatal("a paused queue must stay paused and the job must wait for review:", j, a.state.QueuePaused)
	}
	a.state.QueuePaused = false
	q := a.queueByID("main")
	q.Running = false
	w = httptest.NewRecorder()
	a.prepareDownload(w, "https://example.com/files/s.bin", "s.bin", "browser-stopped")
	if k := jobByRequest(a, "browser-stopped"); k == nil || k.Status != "pending" || q.Running {
		t.Fatal("a stopped queue must not be started silently:", k)
	}
}
