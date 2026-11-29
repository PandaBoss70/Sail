package main

import (
	"errors"
	"time"
)

// Caller holds App.mu. Reordering affects waiting jobs only, never live workers.
func (a *App) queueAction(action, id string) error {
	rollback := a.stateRollback()
	switch action {
	case "clear-completed":
		keep := make([]*Job, 0, len(a.state.Jobs))
		for _, j := range a.state.Jobs {
			if j.Status != "complete" || j.Running || validateDynamicEntryRemoval(j) != nil {
				keep = append(keep, j)
			}
		}
		a.state.Jobs = keep
	case "retry-failed":
		for _, j := range a.state.Jobs {
			if j.Status == "error" && !j.Running {
				j.Status = "queued"
				j.RetryAt = 0
				j.RetryCount = 0
				j.Error = ""
			}
		}
	case "pause":
		clearScheduledBatch(a, "main")
		a.state.QueuePaused = true
		if q := a.queueByID("main"); q != nil {
			disableQueueRecurring(q)
			q.Running = false
		}
	case "start":
		clearScheduledBatch(a, "main")
		for _, j := range a.state.Jobs {
			if j.QueueID == "main" {
				j.BatchHeld = false
			}
		}
		a.state.QueuePaused = false
		if q := a.queueByID("main"); q != nil {
			disableQueueRecurring(q)
			q.StartAt = 0
			q.Running = true
		}
	case "up", "down":
		idx := -1
		for i, j := range a.state.Jobs {
			if j.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return errors.New("download not found")
		}
		if (a.state.Jobs[idx].Status != "queued" && a.state.Jobs[idx].Status != "scheduled" && a.state.Jobs[idx].Status != "paused") || a.state.Jobs[idx].Running {
			return errors.New("only waiting downloads can be reordered")
		}
		step := 1
		if action == "up" {
			step = -1
		}
		for k := idx + step; k >= 0 && k < len(a.state.Jobs); k += step {
			if a.state.Jobs[k].QueueID == a.state.Jobs[idx].QueueID && (a.state.Jobs[k].Status == "queued" || a.state.Jobs[k].Status == "scheduled" || a.state.Jobs[k].Status == "paused") && !a.state.Jobs[k].Running {
				a.state.Jobs[idx], a.state.Jobs[k] = a.state.Jobs[k], a.state.Jobs[idx]
				break
			}
		}
	default:
		return errors.New("unknown queue action")
	}
	if e := a.save(); e != nil {
		rollback()
		return e
	}
	return nil
}

func (a *App) prepareDesktopClose() {
	a.grabber.clear()
	a.mu.Lock()
	a.closing = true
	a.portableRestartReview = portableRestartReview{}
	a.portablePlanReview = portablePlanReview{}
	a.portablePlanExportReview = portablePlanExportReview{}
	a.syncCandidateReviews.clear()
	a.syncDiscardReviews.clear()
	for id, cancel := range a.syncChecks {
		cancel()
		for _, j := range a.state.Jobs {
			if j.ID == id {
				j.SyncCheckStatus = "canceled"
			}
		}
	}
	for _, q := range a.state.Queues {
		q.Running = false
	}
	a.state.QueuePaused = true
	for _, j := range a.state.Jobs {
		if j.Running && j.Status == "complete" && j.SyncCaptureStatus == "checking" {
			j.SyncCaptureRequested = false
			j.SyncCaptureStatus = "review"
			if j.cancel != nil {
				j.cancel()
			}
		}
		if j.Running && j.Status != "complete" {
			j.Status = "paused"
			if j.cancel != nil {
				j.cancel()
			}
		}
	}
	a.save()
	a.mu.Unlock()
	for n := 0; n < 100; n++ {
		a.mu.Lock()
		busy := false
		for _, j := range a.state.Jobs {
			busy = busy || j.Running
		}
		a.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
}
