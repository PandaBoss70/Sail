package main

import (
	"context"
	"errors"
	"sync"
	"time"
)

type sailSyncCandidateReview struct {
	Token   string
	Size    int64
	Expires time.Time
}
type syncCandidateReviewEntry struct {
	member, memberToken, quotaToken string
	identity                        sailSyncIdentity
	expires                         time.Time
}
type syncCandidateReviews struct {
	mu         sync.Mutex
	generation uint64
	timer      *time.Timer
	entry      syncCandidateReviewEntry
	token      string
}

func (p *syncCandidateReviews) clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.generation++
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	p.entry = syncCandidateReviewEntry{}
	p.token = ""
}
func (p *syncCandidateReviews) store(entry syncCandidateReviewEntry) sailSyncCandidateReview {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.generation++
	if p.timer != nil {
		p.timer.Stop()
	}
	generation := p.generation
	p.entry = entry
	p.token = randomID(24)
	p.timer = time.AfterFunc(time.Until(entry.expires), func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.generation == generation {
			p.entry = syncCandidateReviewEntry{}
			p.token = ""
			p.timer = nil
		}
	})
	return sailSyncCandidateReview{Token: p.token, Size: entry.identity.Size, Expires: entry.expires}
}
func (p *syncCandidateReviews) consume(token string, now time.Time) (syncCandidateReviewEntry, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if token == "" || token != p.token || !now.Before(p.entry.expires) {
		return syncCandidateReviewEntry{}, false
	}
	out := p.entry
	p.generation++
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	p.entry = syncCandidateReviewEntry{}
	p.token = ""
	return out, true
}

// Unexposed preparation, read-only metadata+disk hashes. A single review slot
// intentionally replaces the prior review. It never downloads candidate bytes.
func (a *App) prepareSyncCandidate(ctx context.Context, id, memberToken string) (sailSyncCandidateReview, error) {
	var out sailSyncCandidateReview
	bad := errors.New("Synchronization member changed; review again")
	a.mu.Lock()
	var job *Job
	for _, j := range a.state.Jobs {
		if j.ID == id {
			job = j
			break
		}
	}
	b, ok := a.state.SyncEvidence[id]
	if !ok || job == nil || job.Running || job.Status != "complete" || job.SyncCheckStatus != "candidate" || !job.SyncCaptureRequested || syncMemberToken(job, b) != memberToken || a.syncChecks[id] != nil || a.closing {
		a.mu.Unlock()
		return out, bad
	}
	quotaToken := a.downloadQuotaToken()
	a.mu.Unlock()
	if e := verifySailSyncBaseline(ctx, b.Local); e != nil {
		return out, e
	}
	if b.Policy.Proxy.Mode == "environment" || b.Policy.Proxy.Mode == "system" {
		return out, bad
	}
	client := transferClientForProxy(b.Policy.Proxy)
	defer client.CloseIdleConnections()
	probe, e := probeSailSyncRepresentation(ctx, client, b.Source, b.Policy.UserAgent, b.Policy.Referrer)
	if e != nil {
		return out, e
	}
	plan, e := newSailSyncCandidatePlan(b, probe)
	if e != nil {
		return out, e
	}
	if e = verifySailSyncBaseline(ctx, b.Local); e != nil {
		return out, e
	}
	// This is a best-effort free-space check, not a reservation. Candidate bytes
	// plus metadata margin are required; subsequent write errors retain safely.
	if e = ensureDynamicSpace(a.dir, uint64(plan.current.Size)+(16<<20)); e != nil {
		return out, errors.New("Synchronization candidate has insufficient or unknown free space")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	current, ok := a.state.SyncEvidence[id]
	present := false
	for _, j := range a.state.Jobs {
		if j == job {
			present = true
			break
		}
	}
	if !ok || !present || syncMemberToken(job, current) != memberToken || a.downloadQuotaToken() != quotaToken || a.syncChecks[id] != nil || a.closing || ctx.Err() != nil {
		return out, bad
	}
	return a.syncCandidateReviews.store(syncCandidateReviewEntry{member: id, memberToken: memberToken, quotaToken: quotaToken, identity: plan.current, expires: time.Now().Add(10 * time.Minute)}), nil
}
func (a *App) runReviewedSyncCandidate(ctx context.Context, token string) (sailSyncCandidateStage, error) {
	entry, ok := a.syncCandidateReviews.consume(token, time.Now())
	if !ok {
		return sailSyncCandidateStage{}, errors.New("Synchronization candidate review expired or changed")
	}
	a.mu.Lock()
	quotaMatches := a.downloadQuotaToken() == entry.quotaToken
	a.mu.Unlock()
	if !quotaMatches {
		return sailSyncCandidateStage{}, errors.New("Synchronization candidate quota changed; review again")
	}
	return a.stageReviewedSyncCandidate(ctx, entry.member, entry.memberToken, &entry.identity, entry.quotaToken)
}

func (p *syncCandidateReviews) clearMember(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entry.member != id {
		return
	}
	p.generation++
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	p.entry = syncCandidateReviewEntry{}
	p.token = ""
}
