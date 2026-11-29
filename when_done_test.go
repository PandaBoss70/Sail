package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func doneApp(t *testing.T) (*App, *int32) {
	a := testApp(t)
	n := new(int32)
	a.exitFn = func() { atomic.AddInt32(n, 1) }
	a.state.WhenDone = "exit"
	return a, n
}

func TestWhenDoneDisarmedUntilWorkSeen(t *testing.T) {
	a, n := doneApp(t)
	now := time.Now()
	a.mu.Lock()
	a.doneStep(now)
	a.doneStep(now.Add(time.Hour))
	a.mu.Unlock()
	if atomic.LoadInt32(n) != 0 || !a.doneDeadline.IsZero() {
		t.Fatal("must not arm without work seen")
	}
}

func TestWhenDoneCountdownCancelAndNewWork(t *testing.T) {
	a, n := doneApp(t)
	j := &Job{ID: "a", URL: "https://x.example.org/a", Status: "downloading", Running: true}
	a.state.Jobs = []*Job{j}
	now := time.Now()
	a.mu.Lock()
	a.doneStep(now) // sees work
	j.Status, j.Running = "complete", false
	a.doneStep(now.Add(time.Second)) // starts countdown
	if a.doneDeadline.IsZero() || a.doneSecsLeft() == 0 {
		t.Fatal("countdown must start")
	}
	// new work at the last instant resets it
	a.doneStep(now.Add(doneCountdown))
	j2 := &Job{ID: "b", Status: "queued"}
	a.state.Jobs = append(a.state.Jobs, j2)
	a.doneStep(now.Add(doneCountdown + time.Second))
	if !a.doneDeadline.IsZero() {
		t.Fatal("new work must cancel countdown")
	}
	j2.Status = "complete"
	a.doneStep(now.Add(2 * doneCountdown))
	a.doneCancel() // user cancels
	a.doneStep(now.Add(10 * doneCountdown))
	a.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	if atomic.LoadInt32(n) != 0 {
		t.Fatal("canceled countdown must not exit")
	}
}

func TestWhenDoneExitsOnceAfterQuiescence(t *testing.T) {
	a, n := doneApp(t)
	j := &Job{ID: "a", Status: "downloading", Running: true}
	a.state.Jobs = []*Job{j}
	now := time.Now()
	a.mu.Lock()
	a.doneStep(now)
	j.Status, j.Running = "complete", false
	a.doneStep(now.Add(time.Second))
	a.doneStep(now.Add(time.Second + doneCountdown - time.Millisecond))
	a.mu.Unlock()
	if atomic.LoadInt32(n) != 0 {
		t.Fatal("too early")
	}
	a.mu.Lock()
	a.doneStep(now.Add(time.Second + doneCountdown + time.Millisecond))
	a.doneStep(now.Add(time.Minute * 5))
	a.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	if atomic.LoadInt32(n) != 1 {
		t.Fatalf("exit calls %d", atomic.LoadInt32(n))
	}
}

func TestWhenDoneBlockedByHiddenWork(t *testing.T) {
	cases := map[string]func(a *App){
		"review":    func(a *App) { a.state.Jobs = []*Job{{ID: "r", Status: "review"}} },
		"retry":     func(a *App) { a.state.Jobs = []*Job{{ID: "r", Status: "error", RetryAt: 5}} },
		"scheduled": func(a *App) { a.state.Jobs = []*Job{{ID: "r", Status: "paused", ScheduledAt: 5}} },
		"recurring": func(a *App) {
			a.state.Queues = append(a.state.Queues, &DownloadQueue{ID: "q", Recurring: &QueueRecurringPolicy{Enabled: true}})
		},
		"zip": func(a *App) { a.zipPreviewBusy = true },
		"portable-review": func(a *App) {
			a.portablePlanReview = portablePlanReview{Token: "t", Expires: time.Now().Add(time.Minute)}
		},
		"sync-review": func(a *App) { a.syncCandidateReviews.token = "t" },
		"ui-hold":     func(a *App) { a.uiHoldUntil = time.Now().Add(time.Minute) },
		"video":       func(a *App) { a.pendingVideoURL = "https://x.example.org/v" },
		"sync":        func(a *App) { a.syncChecks = map[string]context.CancelFunc{"s": func() {}} },
		"tool":        func(a *App) { a.toolApplyMu.Lock() },
		"clip": func(a *App) {
			a.state.ClipboardCapture = true
			a.clip.offer([]string{"https://x.example.org/c"}, nil)
		},
	}
	for name, setup := range cases {
		a, n := doneApp(t)
		a.mu.Lock()
		setup(a)
		a.doneSawWork = true
		now := time.Now()
		a.doneStep(now)
		a.doneStep(now.Add(time.Hour))
		a.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		if atomic.LoadInt32(n) != 0 || a.doneSecsLeft() != 0 {
			t.Errorf("%s: must block", name)
		}
	}
}

func TestWhenDoneSettingValidationAndRoute(t *testing.T) {
	a, _ := doneApp(t)
	a.mu.Lock()
	if a.saveWhenDone("shutdown") == nil || a.saveWhenDone("sleep") == nil {
		t.Error("OS actions must be refused")
	}
	if e := a.saveWhenDone("nothing"); e != nil || a.state.WhenDone != "" {
		t.Error("nothing resets to default")
	}
	a.mu.Unlock()
	if postRoute(t, a, "when-done", "chrome-extension://x", map[string]interface{}{"WhenDone": "exit", "ExpectedSettingsToken": a.settingsTokens()["when-done"]}) != 403 {
		t.Error("extension origin")
	}
	if postRoute(t, a, "when-done", "http://"+a.host, map[string]interface{}{"WhenDone": "exit"}) != 409 {
		t.Error("needs token")
	}
	if postRoute(t, a, "when-done", "http://"+a.host, map[string]interface{}{"WhenDone": "exit", "ExpectedSettingsToken": a.settingsTokens()["when-done"]}) != 200 || a.state.WhenDone != "exit" {
		t.Error("valid change")
	}
}

func TestWhenDoneCommitRefusesNewWork(t *testing.T) {
	a, n := doneApp(t)
	j := &Job{ID: "a", Status: "downloading", Running: true}
	a.state.Jobs = []*Job{j}
	now := time.Now()
	a.mu.Lock()
	a.doneStep(now)
	j.Status, j.Running = "complete", false
	a.doneStep(now.Add(time.Second))
	a.doneStep(now.Add(time.Second + doneCountdown + time.Millisecond))
	a.mu.Unlock()
	if !a.doneCommitted.Load() {
		t.Fatal("must be committed")
	}
	time.Sleep(30 * time.Millisecond)
	if atomic.LoadInt32(n) != 1 {
		t.Fatal("exit")
	}
	for _, route := range []string{"add", "batch-admit", "cli-control", "tools", "video-add"} {
		if c := postRoute(t, a, route, "http://"+a.host, map[string]interface{}{"URL": "https://x.example.org/new"}); c != 503 {
			t.Errorf("%s accepted after commit: %d", route, c)
		}
	}
	if c := postRoute(t, a, "job", "http://"+a.host, map[string]interface{}{"ID": "a", "Action": "resume"}); c != 503 {
		t.Errorf("resume accepted after commit: %d", c)
	}
}

// Production default: the feature is parked. No exit hook, no way to save "exit",
// and a stale saved "exit" never arms, counts down or commits.
func TestWhenDoneParkedInProduction(t *testing.T) {
	if whenDoneEnabled {
		t.Fatal("must default to off")
	}
	a := testApp(t)
	a.mu.Lock()
	if a.saveWhenDone("exit") == nil {
		t.Error("exit must be refused")
	}
	if a.saveWhenDone("nothing") != nil {
		t.Error("nothing must still work")
	}
	a.mu.Unlock()
	if c := postRoute(t, a, "when-done", "http://"+a.host, map[string]interface{}{"WhenDone": "exit", "ExpectedSettingsToken": a.settingsTokens()["when-done"]}); c == 200 {
		t.Error("route must refuse exit")
	}
	a.state.WhenDone = "exit" // stale value from a development build
	j := &Job{ID: "a", Status: "downloading", Running: true}
	a.state.Jobs = []*Job{j}
	now := time.Now()
	a.mu.Lock()
	a.doneStep(now)
	j.Status, j.Running = "complete", false
	a.doneStep(now.Add(time.Second))
	a.doneStep(now.Add(time.Hour))
	a.mu.Unlock()
	if a.doneSecsLeft() != 0 || a.doneCommitted.Load() || a.closing {
		t.Error("stale exit must be inert")
	}
}
