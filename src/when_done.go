package main

import (
	"errors"
	"os"
	"sync"
	"time"
)

// "When all downloads finish": nothing (default) or close Sail. Sail never
// shuts down, sleeps, hibernates, hangs up or signs out the computer. Closing
// is armed only after work was seen while the setting was on, waits a visible
// 30 seconds that the user can cancel, and any new work cancels it.
const doneCountdown = 30 * time.Second

// Parked. Closing safely needs a way to see unsaved browser reviews and to
// refuse admission atomically at the commit point; neither exists yet. Until
// then the setting is unavailable in every build: it cannot be saved, and a
// stale saved value is inert. exitFn is a test-only hook.
var whenDoneEnabled = false

func (a *App) whenDoneAvailable() bool { return whenDoneEnabled || a.exitFn != nil }

func validWhenDone(v string) bool { return v == "" || v == "nothing" || v == "exit" }

// Caller holds a.mu. Anything that could still run, retry, wait for the user or
// start later counts as active work, so closing never cuts it off.
func (a *App) hasActiveWork() bool {
	for _, j := range a.state.Jobs {
		switch j.Status {
		case "downloading", "finalizing", "queued", "scheduled", "review":
			return true
		}
		if j.Running || j.RetryAt > 0 || j.BatchHeld || j.QuotaWaiting > 0 || j.ScheduledAt > 0 && j.Status != "complete" && j.Status != "canceled" {
			return true
		}
	}
	for _, q := range a.state.Queues {
		if q.Recurring != nil && q.Recurring.Enabled {
			return true
		}
	}
	// Work that is not a job: sync checks, quota operations, ZIP preview, video
	// capture waiting for review, a Grabber scan, a tool install or update, and
	// clipboard links waiting for the user. If a lock cannot be taken, assume busy.
	if len(a.syncChecks) > 0 || a.quotaExternalOperations > 0 || a.zipPreviewBusy || a.pendingVideoURL != "" {
		return true
	}
	if !a.grabber.mu.TryLock() {
		return true
	}
	grab := a.grabber.running
	a.grabber.mu.Unlock()
	if grab {
		return true
	}
	if !a.toolApplyMu.TryLock() {
		return true
	}
	a.toolApplyMu.Unlock()
	if a.state.ClipboardCapture && len(a.clip.list()) > 0 {
		return true
	}
	// Pending reviews and grants, and anything the local page says it is holding
	// (unsaved new-download fields or an open dialog).
	now := time.Now()
	if a.portableRestartReview.Token != "" && now.Before(a.portableRestartReview.Expires) ||
		a.portablePlanReview.Token != "" && now.Before(a.portablePlanReview.Expires) ||
		a.portablePlanExportReview.Token != "" && now.Before(a.portablePlanExportReview.Expires) ||
		a.portableDiscardReview.Token != "" && now.Before(a.portableDiscardReview.Expires) ||
		a.portableAdmitPermit != nil || now.Before(a.uiHoldUntil) {
		return true
	}
	for _, mu := range []*sync.Mutex{&a.syncCandidateReviews.mu, &a.syncDiscardReviews.mu} {
		if !mu.TryLock() {
			return true
		}
		mu.Unlock()
	}
	if a.syncCandidateReviews.token != "" || a.syncDiscardReviews.token != "" {
		return true
	}
	return false
}

// Caller holds a.mu. Runs on every scheduler tick.
func (a *App) doneStep(now time.Time) {
	if a.state.WhenDone != "exit" || !a.whenDoneAvailable() {
		a.doneSawWork, a.doneDeadline = false, time.Time{}
		return
	}
	if a.hasActiveWork() {
		a.doneSawWork, a.doneDeadline = true, time.Time{}
		return
	}
	if !a.doneSawWork {
		return
	}
	if a.doneDeadline.IsZero() {
		a.doneDeadline = now.Add(doneCountdown)
		return
	}
	if now.Before(a.doneDeadline) {
		return
	}
	// Commit under the same lock that every request handler holds: the idle check
	// above and this flag are one step, and from here the handler refuses any new
	// work, so nothing can be admitted between the check and the exit.
	a.doneSawWork, a.doneDeadline = false, time.Time{}
	if e := a.save(); e != nil {
		return // state could not be saved: do not close
	}
	a.closing = true
	a.doneCommitted.Store(true)
	exit := a.exitFn
	if exit == nil {
		// The same orderly close as closing the window: pauses running work,
		// keeps every job and saves state, then ends the process.
		exit = func() { a.prepareDesktopClose(); os.Exit(0) }
	}
	go exit()
}

func (a *App) doneSecsLeft() int {
	if a.doneDeadline.IsZero() {
		return 0
	}
	d := int(time.Until(a.doneDeadline).Seconds()) + 1
	if d < 1 {
		d = 1
	}
	return d
}

// Caller holds a.mu.
func (a *App) doneCancel() { a.doneSawWork, a.doneDeadline = false, time.Time{} }

func (a *App) saveWhenDone(v string) error {
	if !validWhenDone(v) {
		return errors.New("Invalid choice")
	}
	if v == "nothing" {
		v = ""
	}
	if v == "exit" && !a.whenDoneAvailable() {
		return errors.New("Closing when downloads finish is not available in this build")
	}
	old := a.state.WhenDone
	a.state.WhenDone = v
	if e := a.save(); e != nil {
		a.state.WhenDone = old
		return e
	}
	a.doneCancel()
	return nil
}
