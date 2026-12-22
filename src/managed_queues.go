package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"
)

type DownloadQueue struct {
	Recurring        *QueueRecurringPolicy
	ID, Name, Folder string
	Running          bool
	Concurrent       int
	SpeedLimit       int64 `json:",omitempty"` // bytes per second shared by the queue's running downloads; 0 means none
	StartAt          int64
}

func (a *App) queueByID(id string) *DownloadQueue {
	if id == "" {
		id = "main"
	}
	for _, q := range a.state.Queues {
		if q.ID == id {
			return q
		}
	}
	return nil
}
func (a *App) initQueues() {
	if len(a.state.Queues) == 0 {
		a.state.Queues = []*DownloadQueue{{ID: "main", Name: "Main queue", Folder: a.state.Folder, Concurrent: 1, Running: !a.state.QueuePaused}}
	}
	for _, j := range a.state.Jobs {
		if j.ConvertResult == "running" || j.ScanResult == "running" {
			// The program that was running when Sail closed is gone; do not show it as still working.
			if j.ConvertResult == "running" {
				j.ConvertResult = ""
			}
			if j.ScanResult == "running" {
				j.ScanResult = ""
			}
		}
		if j.HashVerdict == "running" {
			j.HashVerdict = ""
		}
		if j.QueueID == "" {
			j.QueueID = "main"
		}
	}
}
func (a *App) managedQueue(action, id, name, folder string, concurrent int, at int64) error {
	rollbackFull := a.stateRollback()
	oldQueues := append([]*DownloadQueue(nil), a.state.Queues...)
	oldPaused := a.state.QueuePaused
	queueValues := map[*DownloadQueue]DownloadQueue{}
	for _, q := range a.state.Queues {
		queueValues[q] = *q
	}
	statuses := map[*Job]string{}
	held := map[*Job]bool{}
	for _, j := range a.state.Jobs {
		statuses[j] = j.Status
		held[j] = j.BatchHeld
	}
	var cancelJobs []*Job
	commit := func() error {
		if e := a.save(); e != nil {
			defer rollbackFull()
			a.state.Queues = oldQueues
			a.state.QueuePaused = oldPaused
			for q, v := range queueValues {
				*q = v
			}
			for j, v := range statuses {
				j.Status = v
				j.BatchHeld = held[j]
			}
			return e
		}
		for _, j := range cancelJobs {
			if j.cancel != nil {
				j.cancel()
			}
		}
		return nil
	}
	if action == "create" {
		if len(a.state.Queues) >= 20 {
			return errors.New("Maximum 20 queues")
		}
		if strings.TrimSpace(name) == "" || !filepath.IsAbs(folder) || concurrent < 1 || concurrent > 8 {
			return errors.New("Enter a name, absolute folder and simultaneous files from 1 to 8")
		}
		a.state.Queues = append(a.state.Queues, &DownloadQueue{ID: randomID(6), Name: strings.TrimSpace(name), Folder: folder, Concurrent: concurrent})
		return commit()
	}
	q := a.queueByID(id)
	if q == nil {
		return errors.New("Queue not found")
	}
	switch action {
	case "schedule-batch-release":
		if q.StartAt <= time.Now().Unix() && (q.Recurring == nil || !q.Recurring.Enabled || q.Recurring.NextAt <= time.Now().UnixMilli()) {
			return errors.New("Set a future queue schedule before arming batch entries")
		}
		for _, j := range a.state.Jobs {
			if j.QueueID == q.ID && j.BatchHeld {
				j.BatchReleaseScheduled = true
			}
		}
	case "start":
		disableQueueRecurring(q)
		for _, j := range a.state.Jobs {
			if j.QueueID == q.ID {
				j.BatchHeld = false
			}
		}
		clearScheduledBatch(a, q.ID)
		q.Running = true
		q.StartAt = 0
		if q.ID == "main" {
			a.state.QueuePaused = false
		}
	case "hold":
		clearScheduledBatch(a, q.ID)
		disableQueueRecurring(q)
		q.Running = false
		q.StartAt = 0
		if q.ID == "main" {
			a.state.QueuePaused = true
		}
	case "stop":
		clearScheduledBatch(a, q.ID)
		disableQueueRecurring(q)
		q.Running = false
		q.StartAt = 0
		if q.ID == "main" {
			a.state.QueuePaused = true
		}
		for _, j := range a.state.Jobs {
			if j.QueueID == q.ID && j.Running && j.Status != "complete" {
				j.Status = "paused"
				cancelJobs = append(cancelJobs, j)
			}
		}
	case "save":
		if strings.TrimSpace(name) == "" || !filepath.IsAbs(folder) || concurrent < 1 || concurrent > 8 {
			return errors.New("Enter a name, absolute folder and simultaneous files from 1 to 8")
		}
		q.Name = strings.TrimSpace(name)
		q.Folder = folder
		q.Concurrent = concurrent
	case "schedule":
		if at <= time.Now().Unix() {
			return errors.New("Choose a future queue start time")
		}
		disableQueueRecurring(q)
		clearScheduledBatch(a, q.ID)
		q.StartAt = at
		q.Running = false
	case "delete":
		for _, j := range a.state.Jobs {
			if j.QueueID == q.ID {
				return errors.New("Move or remove this queue's jobs before deleting it")
			}
		}
		if q.ID == "main" {
			return errors.New("Main queue cannot be deleted")
		}
		out := make([]*DownloadQueue, 0, len(a.state.Queues))
		for _, other := range a.state.Queues {
			if other.ID != q.ID {
				out = append(out, other)
			}
		}
		a.state.Queues = out
	default:
		return errors.New("Unknown queue action")
	}
	return commit()
}
func (a *App) startReadyJobs() {
	if a.closing {
		return
	}
	for _, j := range a.state.Jobs {
		if j.QueueID == "" {
			j.QueueID = "main"
		}
	}
	now := time.Now().Unix()
	for _, q := range a.state.Queues {
		if q.StartAt > 0 && q.StartAt <= now {
			rollback := a.stateRollback()
			releaseScheduledBatch(a, q.ID)
			q.Running = true
			q.StartAt = 0
			if q.ID == "main" {
				a.state.QueuePaused = false
			}
			if e := a.save(); e != nil {
				rollback()
				continue
			}
		}
		running := 0
		for _, j := range a.state.Jobs {
			if j.QueueID == q.ID && j.Running && j.Status != "complete" {
				running++
			}
		}
		limit := q.Concurrent
		if limit < 1 {
			limit = 1
		}
		for _, j := range a.state.Jobs {
			if running >= limit {
				break
			}
			if j.QueueID != q.ID || j.Running || j.BatchHeld {
				continue
			}
			// A held, stopped or paused queue starts nothing, not even a job whose own
			// schedule is due: the due job waits, still scheduled, until the queue runs
			// again. (A queue start time or recurring window sets Running, so scheduled
			// jobs in a queue that is meant to run are unaffected.)
			queueRuns := q.Running && !(q.ID == "main" && a.state.QueuePaused)
			due := j.Status == "scheduled" && j.ScheduledAt <= now && queueRuns
			retryDue := j.Status == "error" && j.RetryAt > 0 && j.RetryAt <= now
			ready := (j.Status == "queued" || retryDue) && queueRuns
			if !due && !ready {
				continue
			}
			// Legacy imports and previously queued entries can bypass today's
			// admission checks. A pending retarget still reserves its new path.
			blocked := false
			dest := filepath.Join(a.jobFolder(j), j.Name)
			for _, other := range a.state.Jobs {
				if other.ID != j.ID && other.Status != "canceled" && other.Dynamic != nil && other.Dynamic.PendingFinal != "" && strings.EqualFold(other.Dynamic.PendingFinal, dest) {
					blocked = true
					break
				}
			}
			if blocked {
				previousStatus, previousError, previousRetry := j.Status, j.Error, j.RetryAt
				j.Status = "error"
				j.Error = "Destination is reserved by another download"
				j.RetryAt = 0
				if e := a.save(); e != nil {
					j.Status = previousStatus
					j.Error = previousError
					j.RetryAt = previousRetry
				}
				continue
			}
			ctx, cancel := context.WithCancel(context.Background())
			j.cancel = cancel
			j.Running = true
			j.Status = "downloading"
			sailLogC("QUEUE", "download started: %s (%s)", j.Name, j.Source)
			j.RetryAt = 0
			running++
			safeGo("the download of a job", func() { a.download(ctx, j) })
		}
	}
}

// setQueueSpeedLimit sets the speed limit shared by one queue's running downloads (0 removes it). Caller holds a.mu.
func (a *App) setQueueSpeedLimit(id string, limit int64) error {
	q := a.queueByID(id)
	if q == nil {
		return errors.New("Queue not found")
	}
	if limit < 0 || limit > 1024*1024*1024 {
		return errors.New("Invalid queue speed limit")
	}
	old := q.SpeedLimit
	q.SpeedLimit = limit
	if e := a.save(); e != nil {
		q.SpeedLimit = old
		return e
	}
	return nil
}
