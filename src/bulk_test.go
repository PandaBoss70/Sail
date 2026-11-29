package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBulkInvalidRequestNoPartialMutation(t *testing.T) {
	a := testApp(t)
	a.state.Jobs = []*Job{{ID: "one", Status: "paused"}, {ID: "two", Status: "downloading", Running: true}}
	if a.bulkJobs([]string{"one", "two"}, "resume") == nil {
		t.Fatal("active accepted")
	}
	if a.state.Jobs[0].Status != "paused" {
		t.Fatal("partially changed")
	}
	if a.bulkJobs([]string{"one", "missing"}, "pause") == nil {
		t.Fatal("unknown accepted")
	}
}
func TestBulkPauseAllHoldsEveryQueue(t *testing.T) {
	a := testApp(t)
	a.state.Queues = append(a.state.Queues, &DownloadQueue{ID: "named", Running: true, StartAt: 12345})
	a.state.Jobs = []*Job{{ID: "one", Status: "downloading", Running: true}, {ID: "two", Status: "scheduled", ScheduledAt: 12345}, {ID: "pending", Status: "pending"}}
	if e := a.bulkJobs(nil, "pause-all"); e != nil {
		t.Fatal(e)
	}
	for _, q := range a.state.Queues {
		if q.Running || q.StartAt != 0 {
			t.Fatal("queue not held")
		}
	}
	if a.state.Jobs[0].Status != "paused" || a.state.Jobs[1].Status != "paused" || a.state.Jobs[2].Status != "pending" || a.state.Jobs[1].ScheduledAt != 12345 {
		t.Fatal("state lost")
	}
}
func TestBulkRemoveNeverDeletesFiles(t *testing.T) {
	a := testApp(t)
	p := filepath.Join(a.dir, "kept.part")
	os.WriteFile(p, []byte("private"), 0600)
	a.state.Jobs = []*Job{{ID: "one", Status: "paused", Name: "kept.part"}, {ID: "two", Status: "pending"}}
	if a.bulkJobs([]string{"one", "two"}, "remove") == nil {
		t.Fatal("pending removed")
	}
	if len(a.state.Jobs) != 2 {
		t.Fatal("partial mutation")
	}
	if e := a.bulkJobs([]string{"one"}, "remove"); e != nil {
		t.Fatal(e)
	}
	if len(a.state.Jobs) != 1 {
		t.Fatal("not removed")
	}
	if _, e := os.Stat(p); e != nil {
		t.Fatal("file touched")
	}
}
func TestBulkResumePreservesQueueHoldAndOrder(t *testing.T) {
	a := testApp(t)
	a.state.QueuePaused = true
	a.state.Queues[0].Running = false
	a.state.Jobs = []*Job{{ID: "one", Status: "paused"}, {ID: "two", Status: "error"}}
	if e := a.bulkJobs([]string{"two", "one"}, "resume"); e != nil {
		t.Fatal(e)
	}
	if !a.state.QueuePaused || a.state.Queues[0].Running || a.state.Jobs[0].ID != "one" {
		t.Fatal("hold or order changed")
	}
	for _, j := range a.state.Jobs {
		if j.Status != "queued" {
			t.Fatal("not queued")
		}
	}
}
