package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBatchAdmissionAtomicHeldAndIdempotent(t *testing.T) {
	a := testApp(t)
	q := a.queueByID("main")
	q.Running = true
	q.StartAt = 123
	a.state.QueuePaused = false
	es := []BatchAdmissionEntry{{"https://example.com/a.bin", "a.bin"}, {"https://example.com/b.bin", "b.bin"}}
	ids, e := a.admitBatch(es, "main", "", "request-one")
	if e != nil || len(ids) != 2 {
		t.Fatal(ids, e)
	}
	if !q.Running || q.StartAt != 123 || a.state.QueuePaused || !a.state.Jobs[0].BatchHeld {
		t.Fatal("batch did not preserve queue intent or hold entries")
	}
	again, e := a.admitBatch(es, "main", "", "request-one")
	if e != nil || len(a.state.Jobs) != 2 || again[0] != ids[0] {
		t.Fatal("duplicate batch", e)
	}
	es[0].URL = "https://example.com/different"
	if _, e := a.admitBatch(es, "main", "", "request-one"); e == nil {
		t.Fatal("idempotency conflict ignored")
	}
	b, e := newApp(a.dir)
	if e != nil || len(b.state.Jobs) != 2 {
		t.Fatal("not durable", e)
	}
}
func TestBatchAdmissionValidationAndSaveRollback(t *testing.T) {
	a := testApp(t)
	q := a.queueByID("main")
	q.Running = true
	oldPaused := a.state.QueuePaused
	if _, e := a.admitBatch([]BatchAdmissionEntry{{"https://example.com/a", "same.bin"}, {"https://example.com/b", "same.bin"}}, "main", "", "collision"); e == nil || len(a.state.Jobs) != 0 || !q.Running {
		t.Fatal("partial invalid mutation")
	}
	a.dir = filepath.Join(a.dir, "block")
	os.WriteFile(a.dir, []byte("x"), 0600)
	if _, e := a.admitBatch([]BatchAdmissionEntry{{"https://example.com/a", "a.bin"}}, "main", "", "save-fail"); e == nil || len(a.state.Jobs) != 0 || !q.Running || a.state.QueuePaused != oldPaused {
		t.Fatal("save rollback failed", e)
	}
}
func TestBatchReceiptSurvivesRemovalAndRestart(t *testing.T) {
	a := testApp(t)
	es := []BatchAdmissionEntry{{"https://example.com/a.zip", ""}, {"https://example.com/b.zip", ""}}
	ids, e := a.admitBatch(es, "main", "", "receipt")
	if e != nil {
		t.Fatal(e)
	}
	a.state.Jobs = a.state.Jobs[1:]
	again, e := a.admitBatch(es, "main", "", "receipt")
	if e != nil || len(again) != 2 || again[0] != ids[0] || len(a.state.Jobs) != 1 {
		t.Fatal("partial removal recreated or lost receipt", again, e)
	}
	a.state.Jobs = nil
	if e = a.save(); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	again, e = b.admitBatch(es, "main", "", "receipt")
	if e != nil || len(again) != 2 || len(b.state.Jobs) != 0 {
		t.Fatal("full removal recreated", again, e)
	}
}

func TestBatchReceiptRetryAfterQueueRemoval(t *testing.T) {
	a := testApp(t)
	es := []BatchAdmissionEntry{{"https://example.com/a.zip", ""}}
	ids, e := a.admitBatch(es, "main", "", "queue-deleted")
	if e != nil {
		t.Fatal(e)
	}
	a.state.Queues = nil
	a.state.Jobs = nil
	got, e := a.admitBatch(es, "main", "", "queue-deleted")
	if e != nil || len(got) != 1 || got[0] != ids[0] || len(a.state.Jobs) != 0 {
		t.Fatal(got, e)
	}
}
