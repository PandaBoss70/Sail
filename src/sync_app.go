package main

import (
	"context"
)

// Caller holds App.mu. Never send private evidence to the page or extension.
func (a *App) syncSafeState() State {
	out := a.state
	out.SyncEvidence = nil
	// Proxy login references stay on this device: the page and the extension never see them.
	out.DownloadProxy = out.DownloadProxy.withoutLogins()
	hasRef := false
	for _, j := range out.Jobs {
		hasRef = hasRef || j.Proxy != j.Proxy.withoutLogins()
	}
	if hasRef {
		jobs := make([]*Job, len(out.Jobs))
		for i, j := range out.Jobs {
			if j.Proxy != j.Proxy.withoutLogins() {
				c := *j
				c.Proxy = c.Proxy.withoutLogins()
				jobs[i] = &c
			} else {
				jobs[i] = j
			}
		}
		out.Jobs = jobs
	}
	// Saved Grabber findings may hold private path or query text. Generic state
	// readers never get them; only the explicit project-compare route reads them.
	if len(out.GrabberProjects) > 0 {
		ps := make([]GrabberProject, len(out.GrabberProjects))
		copy(ps, out.GrabberProjects)
		for i := range ps {
			if ps[i].Snapshot != nil {
				ps[i].Snapshot = nil
			}
		}
		out.GrabberProjects = ps
	}
	// Resume proof (hashes, binding digests, local file names) stays in the saved state and out of what the UI reads.
	out.EarlierPartials = nil
	needs := false
	for _, j := range out.Jobs {
		needs = needs || j.PartState != nil || len(j.SegmentState) > 0 || len(j.Leftovers) > 0 || j.StageSalt != ""
	}
	if needs {
		jobs := make([]*Job, len(out.Jobs))
		for i, j := range out.Jobs {
			if j.PartState != nil || len(j.SegmentState) > 0 || len(j.Leftovers) > 0 || j.StageSalt != "" {
				c := *j
				c.PartState, c.SegmentState = nil, nil
				c.LeftoverCount, c.Leftovers, c.StageSalt = len(j.Leftovers), nil, ""
				jobs[i] = &c
			} else {
				jobs[i] = j
			}
		}
		out.Jobs = jobs
	}
	return out
}

// Internal opt-in path only. No API/UI can enable capture yet. Admission is
// deliberately after durable publication and outside App.mu for network/hash.
func (a *App) admitSyncCapture(ctx context.Context, j *Job, o *sailSyncGETEvidence, published *FilePublishReceipt) {
	if o == nil || published == nil {
		return
	}
	a.mu.Lock()
	if j.Status != "complete" || !j.SyncCaptureRequested || j.PublishReceipt != published {
		a.mu.Unlock()
		return
	}
	receipt := *published
	source := j.URL
	if j.Done != o.n || j.Total != o.n || source != o.source {
		a.mu.Unlock()
		return
	}
	id := j.ID
	j.SyncCaptureStatus = "checking"
	a.mu.Unlock()
	baseline, e := o.finish(ctx, &receipt)
	a.mu.Lock()
	defer a.mu.Unlock()
	if e != nil {
		j.SyncCaptureStatus = "review"
		return
	}
	if !j.SyncCaptureRequested || j.Status != "complete" || j.URL != source || j.Done != receipt.Size || j.Total != receipt.Size || j.PublishReceipt != published || *j.PublishReceipt != receipt {
		return
	}
	currentFinal, _ := a.paths(j)
	if currentFinal != receipt.Final {
		return
	}
	present := false
	for _, member := range a.state.Jobs {
		if member == j && member.ID == id {
			present = true
			break
		}
	}
	if !present {
		return
	}
	// Query/fragment exclusions apply again before persistence, not only plan.
	if !syncDurableSourceEligible(baseline.Source) || (baseline.Policy.Referrer != "" && !syncDurableSourceEligible(baseline.Policy.Referrer)) {
		j.SyncCaptureStatus = "review"
		return
	}
	if _, exists := a.state.SyncEvidence[id]; !exists && len(a.state.SyncEvidence) >= 100 {
		j.SyncCaptureStatus = "review"
		return
	}
	old := a.state.SyncEvidence
	updated := make(map[string]sailSyncVerifiedBaseline, len(old)+1)
	for k, v := range old {
		updated[k] = v
	}
	updated[id] = baseline
	a.state.SyncEvidence = updated
	j.SyncCaptureStatus = "ready"
	if a.save() != nil {
		a.state.SyncEvidence = old
		j.SyncCaptureStatus = "review"
	}
}
