package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Private retained staging outcome. It is neither a completed download nor a
// replacement. No route exposes or resumes these files. Interrupted journals
// remain non-ready forever until an explicit future recovery workflow exists.
var syncCandidateAllocationMu sync.Mutex
var errSyncStageCapacity = errors.New("Synchronization staging folder reached its candidate or entry scan limit")

type sailSyncCandidateStage struct {
	ID, Directory, Status, SHA256 string
	Size                          int64
}
type syncCandidateStageJournal struct {
	Version                int
	ID, Status, SHA256     string
	Size                   int64
	MemberID, MemberToken  string
	PublicationMemberToken string
	Baseline               sailSyncVerifiedBaseline
	Expected               sailSyncIdentity
	Created                time.Time
}

// Not connected to API or scheduler. Caller must carry source-grounded user
// review before calling. Exact member token is consumed for this invocation by
// its checking state; no automatic retries. App quota policy can never be
// bypassed via the low-level helper's nil argument.
func (a *App) stageSyncCandidate(ctx context.Context, id, token string) (sailSyncCandidateStage, error) {
	return a.stageReviewedSyncCandidate(ctx, id, token, nil, "")
}

func (a *App) stageReviewedSyncCandidate(ctx context.Context, id, token string, reviewed *sailSyncIdentity, quotaToken string) (out sailSyncCandidateStage, resultErr error) {
	if reviewed != nil {
		if !validSyncIdentity(*reviewed) {
			return out, errors.New("Synchronization candidate review expired or changed")
		}
		if e := ensureDynamicSpace(a.dir, uint64(reviewed.Size)+(16<<20)); e != nil {
			return out, errors.New("Synchronization candidate has insufficient or unknown free space")
		}
	}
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
	baseline, present := a.state.SyncEvidence[id]
	bad := errors.New("Synchronization member changed; review again")
	if job == nil || !present || job.Running || job.Status != "complete" || job.SyncCheckStatus != "candidate" || !job.SyncCaptureRequested || token != syncMemberToken(job, baseline) || a.syncChecks[id] != nil || a.closing {
		a.mu.Unlock()
		return out, bad
	}
	final, _ := a.paths(job)
	if final != baseline.Local.Final || job.URL != baseline.Source || job.Done != baseline.Local.Identity.Size || job.Total != baseline.Local.Identity.Size {
		a.mu.Unlock()
		return out, bad
	}
	if quotaToken != "" && a.downloadQuotaToken() != quotaToken {
		a.mu.Unlock()
		return out, errors.New("Synchronization candidate quota changed; review again")
	}
	var quota *downloadQuotaCore
	if a.downloadQuotaCommitError != nil || a.downloadQuotaError != nil {
		a.mu.Unlock()
		return out, errors.New("Synchronization candidate quota needs review")
	}
	if policy := a.state.DownloadQuota; policy != nil && policy.Enabled {
		if !validDownloadQuotaPolicy(*policy) || a.downloadQuota == nil || a.downloadQuota.currentError() != nil {
			a.mu.Unlock()
			return out, errors.New("Synchronization candidate quota needs review")
		}
		record := a.downloadQuota.snapshot()
		if record.PolicyID != policy.ID || record.Bytes != policy.Bytes || record.PeriodSeconds != policy.PeriodSeconds {
			a.mu.Unlock()
			return out, errors.New("Synchronization candidate quota needs review")
		}
		quota = a.downloadQuota
	}
	if a.syncChecks == nil {
		a.syncChecks = map[string]context.CancelFunc{}
	}
	a.syncChecks[id] = cancel
	a.quotaExternalOperations++
	job.SyncCheckStatus = "checking"
	activeToken := syncMemberToken(job, baseline)
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.syncChecks, id)
		a.quotaExternalOperations--
		if job.SyncCheckStatus == "checking" {
			job.SyncCheckStatus = "review"
		}
		a.mu.Unlock()
	}()
	// The stable App directory is anchored by a Root handle before allocation.
	syncCandidateAllocationMu.Lock()
	allocationLocked := true
	defer func() {
		if allocationLocked {
			syncCandidateAllocationMu.Unlock()
		}
	}()
	root, e := os.OpenRoot(a.dir)
	if e != nil {
		return out, errors.New("Synchronization candidate stage could not be opened")
	}
	defer root.Close()
	entries, e := root.Open(".")
	if e != nil {
		return out, e
	}
	count, visited := 0, 0
	for {
		list, readErr := entries.ReadDir(128)
		for _, entry := range list {
			visited++
			if strings.HasPrefix(entry.Name(), "sync-candidate-stage-") {
				count++
			}
		}
		if count >= 100 || visited >= 4096 {
			entries.Close()
			return out, errSyncStageCapacity
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			entries.Close()
			return out, errors.New("Synchronization candidate stage could not be opened")
		}
	}
	entries.Close()
	if count >= 100 {
		return out, errSyncStageCapacity
	}
	stageID := "sync-candidate-stage-" + randomID(16)
	if e = root.Mkdir(stageID, 0700); e != nil {
		return out, errors.New("Synchronization candidate stage could not be created")
	}
	out = sailSyncCandidateStage{ID: stageID, Directory: filepath.Join(a.dir, stageID), Status: "incomplete"}
	stage, e := root.OpenRoot(stageID)
	if e != nil {
		return out, e
	}
	defer stage.Close()
	syncCandidateAllocationMu.Unlock()
	allocationLocked = false
	out = sailSyncCandidateStage{ID: stageID, Directory: filepath.Join(a.dir, stageID), Status: "incomplete"}
	publicationToken := ""
	expected := sailSyncIdentity{}
	if reviewed != nil {
		expected = *reviewed
	}
	created := time.Now().UTC()
	journal := func(status string) error {
		body, _ := json.Marshal(syncCandidateStageJournal{Version: 1, ID: stageID, Status: status, SHA256: out.SHA256, Size: out.Size, MemberID: id, MemberToken: activeToken, PublicationMemberToken: publicationToken, Baseline: baseline, Expected: expected, Created: created})
		f, e := stage.OpenFile(status+".json", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		_, e = f.Write(body)
		if e == nil {
			e = f.Sync()
		}
		ce := f.Close()
		if e == nil {
			e = ce
		}
		return e
	}
	defer func() {
		if resultErr != nil {
			out.Status = "failed-retained"
			if err := journal(out.Status); err != nil {
				resultErr = errors.New("Synchronization candidate failed; retained stage journal is unconfirmed")
			}
		}
	}()
	if e = journal("incomplete"); e != nil {
		return out, errors.New("Synchronization candidate journal could not be saved")
	}
	file, e := stage.OpenFile("candidate.data", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return out, errors.New("Synchronization candidate stage could not be created")
	}
	defer file.Close()
	transfer, e := transferReviewedSailSyncCandidate(ctx, baseline, reviewed, quota, nil, file)
	if e != nil {
		return out, e
	}
	if e = file.Sync(); e != nil {
		return out, errors.New("Synchronization candidate stage could not be saved")
	}
	if _, e = file.Seek(0, io.SeekStart); e != nil {
		return out, e
	}
	hash := sha256.New()
	n, e := io.Copy(hash, &contextFileReader{ctx: ctx, r: file})
	if e != nil {
		return out, e
	}
	if transfer.evidence == nil || !transfer.evidence.eof || n != transfer.evidence.n || hex.EncodeToString(hash.Sum(nil)) != hex.EncodeToString(transfer.evidence.digest.Sum(nil)) {
		return out, errors.New("Synchronization candidate stage verification failed")
	}
	// Post-GET HEAD rechecks the candidate descriptor without original-file
	// publication. Stage remains non-ready on any drift or changed membership.
	probeClient := transferClientForProxy(baseline.Policy.Proxy)
	defer probeClient.CloseIdleConnections()
	probe, e := probeSailSyncRepresentation(ctx, probeClient, baseline.Source, baseline.Policy.UserAgent, baseline.Policy.Referrer)
	if e != nil || probe.Identity != transfer.plan.current || probe.Representation != baseline.Representation {
		return out, errors.New("Synchronization candidate changed during staging")
	}
	if e = verifySailSyncBaseline(ctx, baseline.Local); e != nil {
		return out, e
	}
	a.mu.Lock()
	current, ok := a.state.SyncEvidence[id]
	memberPresent := false
	for _, v := range a.state.Jobs {
		if v == job {
			memberPresent = true
			break
		}
	}
	if ctx.Err() != nil || !memberPresent || !ok || syncMemberToken(job, current) != activeToken || job.Status != "complete" || a.closing {
		a.mu.Unlock()
		return out, bad
	}
	publicationMember := *job
	publicationMember.SyncCheckStatus = "review"
	publicationToken = syncMemberToken(&publicationMember, current)
	a.mu.Unlock()
	expected = transfer.plan.current
	out.Size = n
	out.SHA256 = hex.EncodeToString(hash.Sum(nil))
	out.Status = "verified-bytes-needs-review"
	if e = journal(out.Status); e != nil {
		out.Status = "incomplete"
		return out, errors.New("Synchronization candidate journal could not be saved")
	}
	// Disk IO is outside App.mu. This marker deliberately conveys byte evidence,
	// never ready-to-install authority, even if cancellation/member change races it.
	a.mu.Lock()
	current, ok = a.state.SyncEvidence[id]
	valid := ok && ctx.Err() == nil && syncMemberToken(job, current) == activeToken && !a.closing
	a.mu.Unlock()
	if !valid {
		return out, bad
	}
	// No state/destination mutation, no baseline promotion, no queue dispatch.
	return out, nil
}
