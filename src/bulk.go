package main

import "errors"

// Caller holds App.mu. Validate the entire request before changing any state.
func (a *App) bulkJobs(ids []string, action string) error {
	if action != "pause" && action != "resume" && action != "remove" && action != "pause-all" {
		return errors.New("unknown action")
	}
	chosen := map[string]bool{}
	for _, id := range ids {
		if id != "" {
			chosen[id] = true
		}
	}
	if action != "pause-all" && len(chosen) == 0 {
		return errors.New("Download not found")
	}
	found := map[string]bool{}
	for _, j := range a.state.Jobs {
		if !chosen[j.ID] && action != "pause-all" {
			continue
		}
		found[j.ID] = true
		if action == "remove" {
			if e := validateDynamicEntryRemoval(j); e != nil {
				return e
			}
		}
		if action == "remove" && (j.Running || j.Status == "pending" || j.Status == "queued" || j.Status == "scheduled" || (j.RetryAt > 0 && j.Status != "canceled" && j.Status != "complete")) {
			return errors.New("Pause or cancel active, queued, scheduled and pending downloads before removing entries. No entries or files were removed.")
		}
		if action == "resume" && (j.Running || j.Status != "paused" && j.Status != "error") {
			return errors.New("Only paused or failed downloads can be queued for retry")
		}
	}
	for id := range chosen {
		if !found[id] {
			return errors.New("Download not found")
		}
	}
	fullRollback := a.stateRollback()
	// Persist first, cancel running workers only after a successful durable save.
	oldJobs := append([]*Job(nil), a.state.Jobs...)
	oldPaused := a.state.QueuePaused
	type jobBefore struct {
		j           *Job
		status, err string
	}
	var before []jobBefore
	for _, j := range a.state.Jobs {
		before = append(before, jobBefore{j, j.Status, j.Error})
	}
	type queueBefore struct {
		q       *DownloadQueue
		running bool
		at      int64
	}
	var queues []queueBefore
	for _, q := range a.state.Queues {
		queues = append(queues, queueBefore{q, q.Running, q.StartAt})
	}
	var cancellations []*Job
	if action == "pause-all" {
		for _, q := range a.state.Queues {
			clearScheduledBatch(a, q.ID)
			disableQueueRecurring(q)
			q.Running = false
			q.StartAt = 0
		}
		a.state.QueuePaused = true
	}
	keep := make([]*Job, 0, len(a.state.Jobs))
	for _, j := range a.state.Jobs {
		if !chosen[j.ID] && action != "pause-all" {
			keep = append(keep, j)
			continue
		}
		switch action {
		case "pause", "pause-all":
			if j.Status != "complete" && j.Status != "canceled" && (j.Running || j.Status == "queued" || j.Status == "scheduled" || j.RetryAt > 0) {
				j.RetryAt = 0
				j.RetryCount = 0
				j.Status = "paused"
				j.BatchReleaseScheduled = false
				cancellations = append(cancellations, j)
			}
		case "resume":
			j.RetryAt = 0
			j.RetryCount = 0
			j.Status = "queued"
			j.BatchHeld = false
			j.Error = ""
		case "remove":
			continue
		}
		keep = append(keep, j)
	}
	a.state.Jobs = keep
	if e := a.save(); e != nil {
		defer fullRollback()
		a.state.Jobs = oldJobs
		a.state.QueuePaused = oldPaused
		for _, b := range before {
			b.j.Status = b.status
			b.j.Error = b.err
		}
		for _, b := range queues {
			b.q.Running = b.running
			b.q.StartAt = b.at
		}
		return e
	}
	for _, old := range oldJobs {
		present := false
		for _, current := range a.state.Jobs {
			if old == current {
				present = true
				break
			}
		}
		if !present {
			a.syncCandidateReviews.clearMember(old.ID)
		}
	}
	for _, j := range cancellations {
		if j.cancel != nil {
			j.cancel()
		}
	}
	return nil
}
