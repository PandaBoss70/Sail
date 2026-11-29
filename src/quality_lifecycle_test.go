package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestQualityCandidateDuplicateAndConflictLifecycle(t *testing.T) {
	a := testApp(t)
	a.desktop = true
	req := func(url, action string) int {
		return repairRequest(t, a, "desktop-video", map[string]interface{}{"URL": url, "Action": action}).Code
	}
	if req("https://example.test/one", "") != 200 || a.pendingVideoURL != "https://example.test/one" {
		t.Fatal("candidate not stored")
	}
	if req("https://example.test/one", "") != 200 {
		t.Fatal("same candidate cannot refocus")
	}
	if req("https://example.test/two", "") == 200 || a.pendingVideoURL != "https://example.test/one" {
		t.Fatal("new candidate overwrote pending work")
	}
	if req("https://example.test/two", "clear") != 200 || a.pendingVideoURL != "https://example.test/one" {
		t.Fatal("wrong candidate cleared")
	}
	if repairRequest(t, a, "desktop-video", map[string]interface{}{"Action": "clear-view", "ID": a.pendingVideoView}).Code != 200 || a.pendingVideoURL != "" {
		t.Fatal("view close did not clear")
	}
	if req("https://example.test/two", "") != 200 {
		t.Fatal("next candidate blocked")
	}
}
func TestDecisionSaveFailureRestoresQueueAndPending(t *testing.T) {
	for _, action := range []string{"queue", "start", "schedule"} {
		t.Run(action, func(t *testing.T) {
			a := testApp(t)
			q := a.state.Queues[0]
			q.Running = action == "queue"
			a.state.QueuePaused = !q.Running
			oldRun, oldPaused := q.Running, a.state.QueuePaused
			j := &Job{ID: "pending", Name: "file.bin", URL: "https://example.test/file", Status: "pending", Folder: a.state.Folder}
			a.state.Jobs = []*Job{j}
			os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
			w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": action, "Name": j.Name, "Folder": a.state.Folder, "QueueID": "main", "ScheduledAt": int64(4102444800)})
			if w.Code == 200 || j.Status != "pending" || q.Running != oldRun || a.state.QueuePaused != oldPaused {
				t.Fatal("failed decision changed queue or job", w.Code, j, q)
			}
		})
	}
}
