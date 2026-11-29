package main

// Startup structural screening only. It makes no network or file requests,
// grants no replacement authority and never auto-checks a saved source.
func (a *App) screenSyncEvidence() {
	for _, j := range a.state.Jobs {
		// Saved check results are historical, not current startup evidence.
		j.SyncCheckStatus = ""
	}
	accepted := make(map[string]sailSyncVerifiedBaseline)
	for id, b := range a.state.SyncEvidence {
		if !validSyncBaseline(b.Local) || !syncDurableSourceEligible(b.Source) || (b.Policy.Referrer != "" && !syncDurableSourceEligible(b.Policy.Referrer)) {
			continue
		}
		p, e := normalizeDownloadProxy(b.Policy.Proxy)
		if e != nil || p != b.Policy.Proxy || p != p.withoutLogins() || p.Mode == "environment" || p.Mode == "system" {
			continue
		}
		plan, e := planSailSyncTransfer(b.Source, b.Policy.UserAgent, b.Policy.Referrer, p)
		if e != nil || plan.Policy != b.Policy {
			continue
		}
		for _, j := range a.state.Jobs {
			final, _ := a.paths(j)
			if j.ID == id && j.SyncCaptureRequested && j.Status == "complete" && !j.IsVideo && j.Dynamic == nil && j.URL == b.Source && final == b.Local.Final && j.Done == b.Local.Identity.Size && j.Total == b.Local.Identity.Size {
				if len(accepted) >= 100 {
					break
				}
				accepted[id] = b
				j.SyncCaptureStatus = "ready"
				break
			}
		}
	}
	if len(accepted) == 0 {
		a.state.SyncEvidence = nil
	} else {
		a.state.SyncEvidence = accepted
	}
	for _, j := range a.state.Jobs {
		if j.SyncCaptureRequested {
			if _, ok := accepted[j.ID]; !ok {
				j.SyncCaptureStatus = "review"
				j.SyncCheckStatus = ""
			}
		}
	}
}

// Called by save while App.mu is held. Copy-on-write keeps existing rollback
// snapshots valid. No disk reads or network checks under the global lock.
func (a *App) pruneSyncEvidence() {
	if len(a.state.SyncEvidence) == 0 {
		for _, j := range a.state.Jobs {
			if j.SyncCaptureStatus != "checking" {
				j.SyncCheckStatus = ""
				if j.SyncCaptureStatus == "ready" {
					j.SyncCaptureStatus = "review"
				}
			}
		}
		return
	}
	keep := make(map[string]sailSyncVerifiedBaseline)
	for _, j := range a.state.Jobs {
		if len(keep) >= 100 {
			break
		}
		b, ok := a.state.SyncEvidence[j.ID]
		if !ok {
			continue
		}
		final, _ := a.paths(j)
		if j.SyncCaptureRequested && j.Status == "complete" && !j.IsVideo && j.Dynamic == nil && j.URL == b.Source && final == b.Local.Final && j.Done == b.Local.Identity.Size && j.Total == b.Local.Identity.Size {
			keep[j.ID] = b
		}
	}
	a.state.SyncEvidence = keep
	for _, j := range a.state.Jobs {
		if j.SyncCaptureStatus == "ready" {
			if _, ok := keep[j.ID]; !ok {
				j.SyncCaptureStatus = "review"
				j.SyncCheckStatus = ""
			}
		}
	}
}
