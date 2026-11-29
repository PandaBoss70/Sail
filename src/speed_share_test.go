package main

import "testing"

func TestGlobalSpeedLimitIsSharedAcrossRunningDownloads(t *testing.T) {
	a := testApp(t)
	a.state.Limit = 3000 * 1024
	one := &Job{ID: "a", Running: true}
	two := &Job{ID: "b", Running: true}
	three := &Job{ID: "c", Running: true}
	own := int64(50 * 1024)
	four := &Job{ID: "d", Running: true, SpeedLimitOverride: &own}
	idle := &Job{ID: "e"}
	a.state.Jobs = []*Job{one, two, three, four, idle}
	if got := a.jobSpeedLimit(one); got != 1000*1024 {
		t.Fatal("three running downloads must share the limit", got)
	}
	if got := a.jobSpeedLimit(four); got != own {
		t.Fatal("a download's own limit wins", got)
	}
	a.state.Jobs = []*Job{one}
	if got := a.jobSpeedLimit(one); got != 3000*1024 {
		t.Fatal("a single download gets the whole limit", got)
	}
	a.state.Limit = 0
	if a.jobSpeedLimit(one) != 0 {
		t.Fatal("no limit stays no limit")
	}
}

func TestQueueSpeedLimitIsSharedInsideTheQueue(t *testing.T) {
	a := testApp(t)
	a.state.Limit = 0
	a.state.Queues = []*DownloadQueue{{ID: "main", Name: "Main", Concurrent: 2, SpeedLimit: 400 * 1024}, {ID: "other", Name: "Other", Concurrent: 2}}
	x := &Job{ID: "x", QueueID: "main", Running: true}
	y := &Job{ID: "y", QueueID: "main", Running: true}
	z := &Job{ID: "z", QueueID: "other", Running: true}
	a.state.Jobs = []*Job{x, y, z}
	if got := a.jobSpeedLimit(x); got != 200*1024 {
		t.Fatal("two running downloads share the queue limit", got)
	}
	if got := a.jobSpeedLimit(z); got != 0 {
		t.Fatal("another queue is not limited", got)
	}
	a.state.Limit = 100 * 1024
	if got := a.jobSpeedLimit(x); got != 100*1024/3 {
		t.Fatal("the stricter of global and queue wins", got)
	}
	if a.setQueueSpeedLimit("missing", 1) == nil || a.setQueueSpeedLimit("main", -1) == nil {
		t.Fatal("bad queue limit accepted")
	}
}
