package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestBulkSaveFailureRollsBackBeforeCancellation(t *testing.T) {
	a := testApp(t)
	called := false
	j := &Job{ID: "one", Status: "downloading", Running: true, cancel: func() { called = true }}
	a.state.Jobs = []*Job{j}
	a.state.Queues[0].Running = true
	a.state.Queues[0].StartAt = 12345
	a.state.QueuePaused = false
	if e := os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700); e != nil {
		t.Fatal(e)
	}
	if a.bulkJobs(nil, "pause-all") == nil {
		t.Fatal("save should fail")
	}
	if called || j.Status != "downloading" || !a.state.Queues[0].Running || a.state.Queues[0].StartAt != 12345 || a.state.QueuePaused {
		t.Fatal("failed mutation leaked")
	}
}
func TestFinalizingStateAndCancellation(t *testing.T) {
	a := testApp(t)
	j := &Job{Status: "downloading", Running: true, Speed: 42, Segments: []ConnectionInfo{{Speed: 40, Status: "complete"}}}
	if e := a.beginFinalizing(context.Background(), j); e != nil {
		t.Fatal(e)
	}
	if j.Status != "finalizing" || !j.Running || j.Speed != 0 || j.Segments[0].Speed != 0 {
		t.Fatal("not a disk-only active stage")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	j.Status = "paused"
	if a.beginFinalizing(ctx, j) == nil || j.Status != "paused" {
		t.Fatal("cancel ignored")
	}
}
func TestFinalizingInterruptedOnLoad(t *testing.T) {
	a := testApp(t)
	a.state.Jobs = []*Job{{ID: "one", Name: "file", Status: "finalizing", Running: true, Speed: 12}}
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	j := b.state.Jobs[0]
	if j.Status != "paused" || j.Running || j.Speed != 0 {
		t.Fatal("restart claimed live finalization")
	}
}

func TestReloadDoesNotClaimLiveConnections(t *testing.T) {
	a := testApp(t)
	a.state.Jobs = []*Job{{ID: "one", Name: "file.bin", Status: "downloading", Connections: 4, Running: true, Speed: 42, Segments: []ConnectionInfo{{Index: 1, Speed: 21, Status: "downloading", Done: 3, Total: 10}, {Index: 2, Speed: 0, Status: "complete", Done: 10, Total: 10}}}}
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	j := b.state.Jobs[0]
	if j.Running || j.Connections != 0 || j.Speed != 0 || j.Segments[0].Speed != 0 || j.Segments[0].Status != "stopped" || j.Segments[0].Done != 3 || j.Segments[1].Status != "complete" {
		t.Fatal("stale live telemetry or lost bytes", j)
	}
}
