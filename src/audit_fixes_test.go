package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAuditFixPreflightCancelSaveRollback(t *testing.T) {
	for _, action := range []string{"cancel", "browser"} {
		t.Run(action, func(t *testing.T) {
			a := testApp(t)
			j := &Job{ID: "one", Status: "pending", Decision: "awaiting", Error: "kept"}
			a.state.Jobs = []*Job{j}
			os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
			w := repairRequest(t, a, "decision", map[string]interface{}{"ID": "one", "Action": action})
			if w.Code == 200 || j.Status != "pending" || j.Decision != "awaiting" || j.Error != "kept" {
				t.Fatal("failed decision leaked", w.Code, j)
			}
		})
	}
}
func TestAuditFixManagedQueueStopSaveRollback(t *testing.T) {
	a := testApp(t)
	q := a.state.Queues[0]
	q.Running = true
	q.StartAt = 12345
	a.state.QueuePaused = false
	called := false
	j := &Job{ID: "one", QueueID: q.ID, Status: "downloading", Running: true, cancel: func() { called = true }}
	a.state.Jobs = []*Job{j}
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	if a.managedQueue("stop", q.ID, "", "", 0, 0) == nil || called || !q.Running || q.StartAt != 12345 || a.state.QueuePaused || j.Status != "downloading" {
		t.Fatal("failed stop leaked", called, q, j)
	}
}
func TestAuditFixQualityLateGenerationClose(t *testing.T) {
	a := testApp(t)
	a.desktop = true
	send := func(url string) {
		if w := repairRequest(t, a, "desktop-video", map[string]interface{}{"URL": url}); w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	closeView := func(id string) {
		repairRequest(t, a, "desktop-video", map[string]interface{}{"Action": "clear-view", "ID": id})
	}
	send("https://example.test/a")
	old := a.pendingVideoView
	closeView(old)
	send("https://example.test/b")
	now := a.pendingVideoView
	closeView(old)
	closeView("")
	if a.pendingVideoURL != "https://example.test/b" || a.pendingVideoView != now {
		t.Fatal("old close cleared newer candidate")
	}
	closeView(now)
	send("https://example.test/b")
	if a.pendingVideoView == now {
		t.Fatal("generation reused")
	}
	closeView(now)
	if a.pendingVideoURL == "" {
		t.Fatal("same-url old generation cleared new")
	}
}
func TestAuditFixManagedQueueWholeFamilyRollback(t *testing.T) {
	for _, action := range []string{"create", "start", "hold", "stop", "save", "schedule", "delete"} {
		t.Run(action, func(t *testing.T) {
			a := testApp(t)
			a.state.Queues = append(a.state.Queues, &DownloadQueue{ID: "named", Name: "before", Folder: a.state.Folder, Concurrent: 2, Running: true, StartAt: 12345})
			q := a.state.Queues[1]
			os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
			if a.managedQueue(action, "named", "after", filepath.Join(a.dir, "after"), 4, 4102444800) == nil {
				t.Fatal("save unexpectedly succeeded")
			}
			if len(a.state.Queues) != 2 || a.state.Queues[1] != q || q.Name != "before" || q.Concurrent != 2 || !q.Running || q.StartAt != 12345 {
				t.Fatal("failed queue action leaked", a.state.Queues, q)
			}
		})
	}
}
func TestAuditFixJobCancelAndQueueSliceRollback(t *testing.T) {
	a := testApp(t)
	called := false
	j := &Job{ID: "one", Status: "downloading", Decision: "accepted", Running: true, cancel: func() { called = true }}
	a.state.Jobs = []*Job{j, {ID: "done", Status: "complete"}, {ID: "kept", Status: "paused"}}
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	w := repairRequest(t, a, "job", map[string]interface{}{"ID": "one", "Action": "cancel"})
	if w.Code == 200 || called || j.Status != "downloading" || j.Decision != "accepted" {
		t.Fatal("cancel leaked")
	}
	if a.queueAction("clear-completed", "") == nil || len(a.state.Jobs) != 3 || a.state.Jobs[1].ID != "done" || a.state.Jobs[2].ID != "kept" {
		t.Fatal("slice rollback failed")
	}
}
func TestAuditFixQualitySaveFailureRetry(t *testing.T) {
	if _, e := os.Stat(filepath.Join("/usr/local/bin", "yt-dlp")); e != nil {
		t.Skip("video tools are not installed in /usr/local/bin on this machine")
	}
	a := testApp(t)
	t.Setenv("SAIL_VIDEO_TOOLS", "/usr/local/bin")
	token := cacheVideoInspection(a, "https://example.test/media", []VideoChoice{{ID: "v0", Label: "240p", Format: "all", FormatIDs: []string{"v"}}})
	body := map[string]interface{}{"URL": "https://example.test/media", "Inspection": token, "ChoiceID": "v0"}
	tmp := filepath.Join(a.dir, "state.tmp")
	os.Mkdir(tmp, 0700)
	if repairRequest(t, a, "video-add", body).Code == 200 || len(a.state.Jobs) != 0 {
		t.Fatal("failed acceptance persisted")
	}
	os.Remove(tmp)
	if repairRequest(t, a, "video-add", body).Code != 200 || len(a.state.Jobs) != 1 {
		t.Fatal("retry rejected")
	}
	videoInspections.Lock()
	delete(videoInspections.Items, token)
	videoInspections.Unlock()
	if repairRequest(t, a, "video-add", body).Code != 200 || len(a.state.Jobs) != 1 {
		t.Fatal("successful acceptance not idempotent after cache expiry")
	}
}
