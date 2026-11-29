package main

import (
	"context"
	"errors"
)

// Explicit local-page action, never scheduled. Returns generic
// state, never raw URL/header/path errors. Caller initiates one check at a time.
func (a *App) checkSyncMember(ctx context.Context, id, expected string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.mu.Lock()
	var job *Job
	for _, j := range a.state.Jobs {
		if j.ID == id {
			job = j
			break
		}
	}
	b, ok := a.state.SyncEvidence[id]
	if job == nil || !ok || job.Running || job.Status != "complete" || (job.SyncCheckStatus == "checking" || a.syncChecks[id] != nil) || expected != settingsToken(b) {
		a.mu.Unlock()
		return errors.New("Synchronization member changed; review again")
	}
	final, _ := a.paths(job)
	if job.URL != b.Source || final != b.Local.Final || job.Done != b.Local.Identity.Size || job.Total != b.Local.Identity.Size || !job.SyncCaptureRequested {
		a.mu.Unlock()
		return errors.New("Synchronization member changed; review again")
	}
	if a.syncChecks == nil {
		a.syncChecks = make(map[string]context.CancelFunc)
	}
	a.syncChecks[id] = cancel
	defer func() { a.mu.Lock(); delete(a.syncChecks, id); a.mu.Unlock() }()
	job.SyncCheckStatus = "checking"
	checkingToken := syncMemberToken(job, b)
	a.mu.Unlock()
	result, e := checkCapturedSailSyncBaseline(ctx, b)
	var localErr error
	if e != nil && ctx.Err() == nil {
		localErr = verifySailSyncBaseline(ctx, b.Local)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	current, present := a.state.SyncEvidence[id]
	memberPresent := false
	for _, v := range a.state.Jobs {
		if v == job {
			memberPresent = true
			break
		}
	}
	if !memberPresent || !present || syncMemberToken(job, current) != checkingToken || settingsToken(current) != expected || job.Status != "complete" || !job.SyncCaptureRequested {
		job.SyncCheckStatus = "review"
		if ctx.Err() != nil {
			job.SyncCheckStatus = "canceled"
			if memberPresent {
				if e := a.save(); e != nil {
					return errors.New("Synchronization check status could not be saved")
				}
			}
			return nil
		}
		return errors.New("Synchronization member changed; review again")
	}
	if localErr != nil && ctx.Err() == nil {
		updated := make(map[string]sailSyncVerifiedBaseline, len(a.state.SyncEvidence))
		for k, v := range a.state.SyncEvidence {
			if k != id {
				updated[k] = v
			}
		}
		a.state.SyncEvidence = updated
		job.SyncCaptureStatus = "review"
	}
	job.SyncCheckStatus = "unchanged"
	if e != nil {
		job.SyncCheckStatus = "review"
	} else if result.Changed {
		job.SyncCheckStatus = "candidate"
	}
	if ctx.Err() != nil {
		job.SyncCheckStatus = "canceled"
	}
	if saveError := a.save(); saveError != nil {
		job.SyncCheckStatus = "review"
		return errors.New("Synchronization check status could not be saved")
	}
	return nil
}
