package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEventSoundsDefaultOffPersistAndEdges(t *testing.T) {
	a := testApp(t)
	if a.state.SoundOnFailure || a.state.SoundQueueStart || a.state.SoundQueueEnd || a.state.CompletionSound {
		t.Fatal("all sounds must default off")
	}
	r := httptest.NewRequest("POST", "http://"+a.host+"/abc/event-sounds", strings.NewReader(`{"SoundOnFailure":true,"SoundQueueStart":true}`))
	r.Header.Set("X-Sail", "1")
	r.Header.Set("Origin", "http://"+a.host)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.handler(w, r)
	if w.Code != 200 || !a.state.SoundOnFailure || !a.state.SoundQueueStart || a.state.SoundQueueEnd || a.state.CompletionSound {
		t.Fatal("not saved as sent", w.Code, w.Body.String())
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	q := a.queueByID("main")
	q.Running = true
	a.state.Jobs = nil
	if a.queueActive(q) {
		t.Fatal("an empty running queue is not active")
	}
	j := &Job{ID: "j1", QueueID: "main", Status: "queued"}
	a.state.Jobs = []*Job{j}
	if !a.queueActive(q) {
		t.Fatal("a running queue with a queued entry is active")
	}
	j.BatchHeld = true
	if a.queueActive(q) {
		t.Fatal("held entries do not count")
	}
	j.BatchHeld = false
	j.Status, j.ScheduledAt = "scheduled", time.Now().Unix()+3600
	if a.queueActive(q) {
		t.Fatal("a scheduled entry that is not due yet does not make the queue active")
	}
	j.ScheduledAt = time.Now().Unix() - 1
	if !a.queueActive(q) {
		t.Fatal("a due scheduled entry makes the queue active")
	}
	j.Status, j.ScheduledAt, j.RetryAt = "error", 0, time.Now().Unix()+60
	if !a.queueActive(q) {
		t.Fatal("an armed retry keeps the queue active, so no false end sound")
	}
	j.RetryAt = 0
	if a.queueActive(q) {
		t.Fatal("a failed entry with no retry is not active")
	}
	j.Status = "queued"
	q.Running = false
	if a.queueActive(q) {
		t.Fatal("a stopped queue is not active")
	}
	// first pass only records state (no sound on open)
	a.queueWasActive = nil
	a.queueSoundStep()
	if a.queueWasActive == nil {
		t.Fatal("state not seeded")
	}
	// failure sound only without an armed retry
	j.Status, j.RetryAt = "error", 5
	a.maybePlayFailureSound(j)
	if !a.lastFailureSound.IsZero() {
		t.Fatal("no failure sound while a retry is armed")
	}
	j.RetryAt = 0
	a.maybePlayFailureSound(j)
	if a.lastFailureSound.IsZero() {
		t.Fatal("failure time must be recorded so the queue-end beep is not stacked")
	}
}
