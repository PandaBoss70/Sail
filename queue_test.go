package main

import "testing"

func TestQueueControls(t *testing.T) {
	a := testApp(t)
	a.state.Jobs = []*Job{{ID: "active", Status: "downloading", Running: true}, {ID: "a", Status: "queued"}, {ID: "done", Status: "complete"}, {ID: "b", Status: "queued"}}
	if e := a.queueAction("up", "b"); e != nil {
		t.Fatal(e)
	}
	if a.state.Jobs[1].ID != "b" || a.state.Jobs[0].ID != "active" {
		t.Fatal("wrong reorder")
	}
	if a.queueAction("up", "active") == nil {
		t.Fatal("reordered running")
	}
	a.queueAction("pause", "")
	if !a.state.QueuePaused || !a.state.Jobs[0].Running {
		t.Fatal("pause must not stop current")
	}
	a.queueAction("start", "")
	if a.state.QueuePaused {
		t.Fatal("start failed")
	}
	a.queueAction("pause", "")
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	if !b.state.QueuePaused {
		t.Fatal("pause not persisted")
	}
	if b.state.Jobs[1].ID != "b" {
		t.Fatal("order not persisted")
	}
}
func TestRetryAndClearKeepFiles(t *testing.T) {
	a := testApp(t)
	a.state.Jobs = []*Job{{ID: "error", Status: "error", Error: "old error"}, {ID: "done", Status: "complete"}, {ID: "busy", Status: "error", Running: true}, {ID: "paused", Status: "paused"}}
	a.queueAction("retry-failed", "")
	if a.state.Jobs[0].Status != "queued" || a.state.Jobs[0].Error != "" || a.state.Jobs[2].Status != "error" || a.state.Jobs[3].Status != "paused" {
		t.Fatal("retry changed wrong jobs")
	}
	a.queueAction("clear-completed", "")
	if len(a.state.Jobs) != 3 || a.state.Jobs[1].ID != "busy" {
		t.Fatal("clear removed wrong job")
	}
}
