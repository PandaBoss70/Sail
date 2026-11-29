package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAuditV2CLIAddStartQueueSaveFailureRollsBackAll(t *testing.T) {
	a := testApp(t)
	q := a.queueByID("main")
	q.StartAt = 9999999999
	q.Running = false
	q.Recurring = &QueueRecurringPolicy{Enabled: true, NextAt: 9999999999999}
	a.state.QueuePaused = true
	other := &Job{ID: "other", Status: "queued", QueueID: "main", BatchHeld: true, BatchReleaseScheduled: true}
	a.state.Jobs = []*Job{other}
	last := a.state.LastDownloadFolder
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	w, _ := cliAPIFixture(t, a, sailCLICommand{Action: "add", URL: "https://example.test/file", Folder: t.TempDir(), Mode: "start-queue"})
	if w.Code == 200 || len(a.state.Jobs) != 1 || q.Running || !a.state.QueuePaused || q.StartAt != 9999999999 || q.Recurring == nil || !q.Recurring.Enabled || !other.BatchHeld || !other.BatchReleaseScheduled || a.state.LastDownloadFolder != last {
		t.Fatalf("not rolled back code=%d jobs=%d run=%v paused=%v start=%d rec=%+v held=%v sched=%v", w.Code, len(a.state.Jobs), q.Running, a.state.QueuePaused, q.StartAt, q.Recurring, other.BatchHeld, other.BatchReleaseScheduled)
	}
}
