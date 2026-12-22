package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAuditCancelDecisionSaveFailure(t *testing.T) {
	for _, action := range []string{"cancel", "browser"} {
		t.Run(action, func(t *testing.T) {
			a := testApp(t)
			j := &Job{ID: "x", Status: "pending", Decision: "awaiting", Error: "old"}
			a.state.Jobs = []*Job{j}
			os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
			w := repairRequest(t, a, "decision", map[string]interface{}{"ID": "x", "Action": action})
			if w.Code == 200 {
				t.Fatal("expected failure")
			}
			if j.Status != "pending" || j.Decision != "awaiting" || j.Error != "old" {
				t.Fatalf("HTTP%d but live mutation leaked: status=%s decision=%s error=%q", w.Code, j.Status, j.Decision, j.Error)
			}
		})
	}
}
func TestAuditLateQualityCloseClearsNewCandidate(t *testing.T) {
	a := testApp(t)
	a.desktop = true
	call := func(url, action string) {
		w := repairRequest(t, a, "desktop-video", map[string]interface{}{"URL": url, "Action": action})
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	call("https://example.test/A", "")
	call("https://example.test/A", "clear")
	call("https://example.test/B", "")
	// Old A view's deferred POST arrives after B is queued.
	call("", "clear-view")
	if a.pendingVideoURL != "https://example.test/B" {
		t.Fatalf("late old view close erased newer B candidate: %q", a.pendingVideoURL)
	}
}
func TestAuditQueueStopSaveFailure(t *testing.T) {
	a := testApp(t)
	q := a.state.Queues[0]
	q.Running = true
	a.state.QueuePaused = false
	called := false
	j := &Job{ID: "x", QueueID: "main", Status: "downloading", Running: true, cancel: func() { called = true }}
	a.state.Jobs = []*Job{j}
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	if a.managedQueue("stop", "main", "", "", 0, 0) == nil {
		t.Fatal("expected failure")
	}
	if called || !q.Running || j.Status != "downloading" || a.state.QueuePaused {
		t.Fatalf("failed stop still canceled=%t running=%t status=%s held=%t", called, q.Running, j.Status, a.state.QueuePaused)
	}
}
func TestAuditJobPauseSaveFailure(t *testing.T) {
	a := testApp(t)
	called := false
	j := &Job{ID: "x", Status: "downloading", Running: true, cancel: func() { called = true }}
	a.state.Jobs = []*Job{j}
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	w := repairRequest(t, a, "job", map[string]interface{}{"ID": "x", "Action": "pause"})
	if w.Code == 200 {
		t.Fatal("expected failure")
	}
	if called || j.Status != "downloading" {
		t.Fatalf("HTTP%d but worker canceled=%t status=%s", w.Code, called, j.Status)
	}
}
func TestAuditQueueStartSaveFailure(t *testing.T) {
	a := testApp(t)
	a.state.QueuePaused = true
	a.state.Queues[0].Running = false
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	w := repairRequest(t, a, "queue", map[string]interface{}{"Action": "start"})
	if w.Code == 200 {
		t.Fatal("expected failure")
	}
	if !a.state.QueuePaused || a.state.Queues[0].Running {
		t.Fatalf("HTTP%d but queue started live", w.Code)
	}
}
func TestAuditRepeatedQualitySelectionCreatesDuplicateJobs(t *testing.T) {
	if _, e := os.Stat(filepath.Join("/usr/local/bin", "yt-dlp")); e != nil {
		t.Skip("video tools are not installed in /usr/local/bin on this machine")
	}
	a := testApp(t)
	t.Setenv("SAIL_VIDEO_TOOLS", "/usr/local/bin")
	token := cacheVideoInspection(a, "https://example.test/media", []VideoChoice{{ID: "v0", Label: "240p", Height: 240, Format: `all[format_id="v"]`, FormatIDs: []string{"v"}}})
	body := map[string]interface{}{"URL": "https://example.test/media", "Inspection": token, "ChoiceID": "v0"}
	for n := 0; n < 2; n++ {
		w := repairRequest(t, a, "video-add", body)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if len(a.state.Jobs) != 1 {
		t.Fatalf("same inspection/choice retried created %d jobs", len(a.state.Jobs))
	}
}
