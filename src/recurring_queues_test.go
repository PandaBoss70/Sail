package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecurringQueueStartsOnceStopsAndPreservesBatchHold(t *testing.T) {
	a := testApp(t)
	now := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	stop := 9*60 + 1
	p := &QueueRecurringPolicy{Enabled: true, Schedule: SailRecurringSchedule{Timezone: "UTC", StartMinute: 9 * 60, StopMinute: &stop, MissedPolicy: SailScheduleCatchUp}}
	if e := a.setQueueRecurring("main", p, now); e != nil {
		t.Fatal(e)
	}
	q := a.queueByID("main")
	j := &Job{ID: "held", QueueID: "main", Status: "queued", BatchHeld: true}
	a.state.Jobs = []*Job{j}
	at := now.Add(time.Hour)
	a.processRecurringQueues(at)
	if !q.Running || a.state.QueuePaused || q.Recurring.LastOccurrence != at.UnixMilli() {
		t.Fatal("not started")
	}
	a.startReadyJobs()
	if j.Running {
		t.Fatal("scheduled start released batch hold")
	}
	first := q.Recurring.LastOccurrence
	a.processRecurringQueues(at.Add(time.Second))
	if q.Recurring.LastOccurrence != first {
		t.Fatal("duplicate")
	}
	called := false
	j.BatchHeld = false
	j.Status = "downloading"
	j.Running = true
	j.cancel = func() { called = true }
	a.processRecurringQueues(at.Add(time.Minute))
	if q.Running || !a.state.QueuePaused || j.Status != "paused" || !called {
		t.Fatal("not stopped safely")
	}
}
func TestRecurringQueueSaveRollbackAndManualOverride(t *testing.T) {
	a := testApp(t)
	q := a.queueByID("main")
	q.Running = true
	now := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	p := &QueueRecurringPolicy{Enabled: true, Schedule: SailRecurringSchedule{Timezone: "UTC", StartMinute: 9 * 60, MissedPolicy: SailScheduleCatchUp}}
	if e := a.setQueueRecurring("main", p, now); e != nil {
		t.Fatal(e)
	}
	a.dir = filepath.Join(a.dir, "blocked")
	os.WriteFile(a.dir, []byte("x"), 0600)
	next := q.Recurring.NextAt
	a.processRecurringQueues(now.Add(time.Hour))
	if q.Running || q.Recurring.NextAt != next || q.Recurring.LastOccurrence != 0 {
		t.Fatal("transition failed rollback")
	}
	if e := a.managedQueue("hold", "main", "", "", 0, 0); e == nil || !q.Recurring.Enabled {
		t.Fatal("manual failure discarded recurring")
	}
}
func TestBulkPolicyRollbackIncludesRecurringAndBatchHold(t *testing.T) {
	a := testApp(t)
	q := a.queueByID("main")
	q.Recurring = &QueueRecurringPolicy{Enabled: true, NextAt: 123}
	j := &Job{ID: "hold", Status: "paused", BatchHeld: true}
	a.state.Jobs = []*Job{j}
	a.dir = filepath.Join(a.dir, "blocked")
	os.WriteFile(a.dir, []byte("x"), 0600)
	if a.bulkJobs(nil, "pause-all") == nil || !q.Recurring.Enabled || q.Recurring.NextAt != 123 {
		t.Fatal("failed pause-all lost schedule")
	}
	if a.bulkJobs([]string{j.ID}, "resume") == nil || !j.BatchHeld || j.Status != "paused" {
		t.Fatal("failed bulk resume released held job")
	}
}
func TestMainQueueStartDisablesRecurringAndOneShot(t *testing.T) {
	a := testApp(t)
	q := a.queueByID("main")
	q.Recurring = &QueueRecurringPolicy{Enabled: true, NextAt: 123}
	q.StartAt = 456
	a.state.Jobs = []*Job{{ID: "batch", QueueID: "main", Status: "queued", BatchHeld: true}}
	if e := a.queueAction("start", ""); e != nil {
		t.Fatal(e)
	}
	if q.Recurring.Enabled || q.StartAt != 0 || !q.Running || a.state.Jobs[0].BatchHeld {
		t.Fatal("explicit main start did not replace schedule/release entries")
	}
}
func TestDisabledRecurringStillValidatesAndBounds(t *testing.T) {
	a := testApp(t)
	now := time.Now()
	for _, p := range []*QueueRecurringPolicy{{Enabled: false, Schedule: SailRecurringSchedule{Weekdays: make([]time.Weekday, 10000)}}, {Enabled: false, Schedule: SailRecurringSchedule{Timezone: "nonsense"}}} {
		if e := a.setQueueRecurring("main", p, now); e == nil {
			t.Fatal("disabled malformed policy accepted")
		}
	}
}
func TestExplicitScheduledBatchReleaseIsScopedAndDurable(t *testing.T) {
	a := testApp(t)
	q := a.queueByID("main")
	q.StartAt = time.Now().Unix() + 100
	q.Running = false
	j := &Job{ID: "old", QueueID: "main", Status: "queued", BatchHeld: true}
	a.state.Jobs = []*Job{j}
	if e := a.managedQueue("schedule-batch-release", "main", "", "", 0, 0); e != nil {
		t.Fatal(e)
	}
	later := &Job{ID: "later", QueueID: "main", Status: "queued", BatchHeld: true}
	a.state.Jobs = append(a.state.Jobs, later)
	if !j.BatchHeld || !j.BatchReleaseScheduled {
		t.Fatal("arming dispatched entry")
	}
	// No actual network: lock both statuses to paused, release is still observable.
	j.Status = "paused"
	later.Status = "paused"
	q.StartAt = time.Now().Unix() - 1
	a.startReadyJobs()
	if j.BatchHeld || j.BatchReleaseScheduled || !later.BatchHeld {
		t.Fatal("release was not scoped")
	}
	j.BatchHeld = true
	j.BatchReleaseScheduled = true
	if e := a.managedQueue("hold", "main", "", "", 0, 0); e != nil || j.BatchReleaseScheduled {
		t.Fatal("manual hold kept scheduled release")
	}
	q.StartAt = time.Now().Unix() + 100
	a.dir = filepath.Join(a.dir, "bad")
	os.WriteFile(a.dir, []byte("x"), 0600)
	if a.managedQueue("schedule-batch-release", "main", "", "", 0, 0) == nil || j.BatchReleaseScheduled {
		t.Fatal("failed arm leaked")
	}
	j.BatchReleaseScheduled = true
	q.StartAt = time.Now().Unix() - 1
	a.startReadyJobs()
	if !j.BatchHeld || !j.BatchReleaseScheduled || q.Running {
		t.Fatal("failed occurrence save released entries")
	}
}
func TestRecurringReleasesOnlyArmedBatchAndRollsBack(t *testing.T) {
	a := testApp(t)
	now := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	p := &QueueRecurringPolicy{Enabled: true, Schedule: SailRecurringSchedule{Timezone: "UTC", StartMinute: 9 * 60, MissedPolicy: SailScheduleCatchUp}}
	if e := a.setQueueRecurring("main", p, now); e != nil {
		t.Fatal(e)
	}
	j := &Job{ID: "arm", QueueID: "main", Status: "paused", BatchHeld: true, BatchReleaseScheduled: true}
	later := &Job{ID: "later", QueueID: "main", Status: "paused", BatchHeld: true}
	a.state.Jobs = []*Job{j, later}
	// Fail the durable start first.
	good := a.dir
	a.dir = filepath.Join(good, "bad")
	os.WriteFile(a.dir, []byte("x"), 0600)
	a.processRecurringQueues(now.Add(time.Hour))
	if !j.BatchHeld || !j.BatchReleaseScheduled || a.queueByID("main").Running {
		t.Fatal("failed recurring save released entry")
	}
	a.dir = good
	a.processRecurringQueues(now.Add(time.Hour))
	if j.BatchHeld || j.BatchReleaseScheduled || !later.BatchHeld {
		t.Fatal("recurring release wrong scope")
	}
}
