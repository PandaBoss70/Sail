package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

func syncMemberToken(j *Job, b sailSyncVerifiedBaseline) string {
	return settingsToken([]interface{}{j.ID, j.Status, j.Running, j.SyncCaptureRequested, j.URL, j.Folder, j.Name, j.Done, j.Total, j.Referrer, j.UserAgent, j.Proxy, j.SyncCheckStatus, b})
}
func (a *App) syncAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "http://"+a.host {
		http.Error(w, "Synchronization requires the local Sail page", 403)
		return
	}
	var q struct {
		Action, ID, Token, Confirmation string
		Enabled                         bool
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil {
		http.Error(w, "Invalid synchronization request", 400)
		return
	}
	var extra interface{}
	if d.Decode(&extra) != io.EOF {
		http.Error(w, "Invalid synchronization request", 400)
		return
	}
	a.mu.Lock()
	switch q.Action {
	case "candidate-inventory":
		a.mu.Unlock()
		items, e := a.retainedSyncCandidates(r.Context())
		if e != nil {
			http.Error(w, "Retained synchronization stages need manual review", 400)
			return
		}
		jsonOut(w, map[string]interface{}{"Stages": items})
		return
	case "candidate-discard-review":
		a.mu.Unlock()
		review, e := a.reviewSyncCandidateDiscard(r.Context(), q.ID)
		if e != nil {
			http.Error(w, "Retained synchronization stages need manual review", 400)
			return
		}
		review.Token = a.syncDiscardReviews.store(q.ID, review.Token)
		jsonOut(w, review)
		return
	case "candidate-discard":
		a.mu.Unlock()
		if q.Confirmation != q.ID || !validSyncStageID(q.ID) {
			http.Error(w, "Discard not started. Enter the exact stage ID and review again.", 400)
			return
		}
		manifest, valid := a.syncDiscardReviews.consume(q.ID, q.Token)
		if !valid {
			http.Error(w, "Discard not started. The review expired or changed; review again.", 400)
			return
		}
		if e := a.discardSyncCandidate(r.Context(), q.ID, manifest, q.Confirmation); e != nil {
			if errors.Is(e, errSyncDiscardPartial) {
				http.Error(w, "Discard may be partial. Inspect retained stages before trying again.", 400)
			} else if errors.Is(e, errSyncDiscardBusy) {
				http.Error(w, "Discard not started. Synchronization work is active; stop it, then obtain a new discard review.", 400)
			} else if errors.Is(e, errSyncDiscardUnexpected) {
				http.Error(w, "Discard not started. Unexpected files need manual inspection; then obtain a new discard review.", 400)
			} else {
				http.Error(w, "Discard not started. The stage changed or is unavailable; obtain a new discard review.", 400)
			}
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "candidate-run":
		a.mu.Unlock()
		stage, e := a.runReviewedSyncCandidate(r.Context(), q.Token)
		if e != nil {
			if errors.Is(e, errSyncStageCapacity) {
				http.Error(w, "Candidate not started. Inspect and discard retained stages to free retention slots; a folder entry scan limit may also apply.", 400)
			} else if stage.ID == "" {
				http.Error(w, "Candidate not started. Review the member, quota, free space and review expiry again.", 400)
			} else {
				http.Error(w, "Candidate staging failed. Private partial data was retained; refresh retained stages for review.", 400)
			}
			return
		}
		jsonOut(w, map[string]interface{}{"ID": stage.ID, "Status": stage.Status, "Size": stage.Size})
		return
	}
	var j *Job
	for _, v := range a.state.Jobs {
		if v.ID == q.ID {
			j = v
			break
		}
	}
	if j == nil {
		a.mu.Unlock()
		http.Error(w, "Download not found", 400)
		return
	}
	b := a.state.SyncEvidence[j.ID]
	if q.Action == "review" {
		token := syncMemberToken(j, b)
		a.mu.Unlock()
		jsonOut(w, map[string]string{"Token": token})
		return
	}
	if q.Token != syncMemberToken(j, b) {
		a.mu.Unlock()
		http.Error(w, "Synchronization member changed; review again", 400)
		return
	}
	switch q.Action {
	case "candidate-prepare":
		memberToken := q.Token
		a.mu.Unlock()
		review, e := a.prepareSyncCandidate(r.Context(), q.ID, memberToken)
		if e != nil {
			http.Error(w, "Synchronization candidate could not be prepared; review member, quota and free space", 400)
			return
		}
		jsonOut(w, review)
		return
	case "cancel-check":
		if cancel := a.syncChecks[j.ID]; cancel != nil {
			oldStatus := j.SyncCheckStatus
			j.SyncCheckStatus = "canceled"
			if e := a.save(); e != nil {
				j.SyncCheckStatus = oldStatus
				a.mu.Unlock()
				http.Error(w, "Synchronization check status could not be saved", 400)
				return
			}
			cancel()
		}
		a.mu.Unlock()
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "capture":
		if j.Running || j.IsVideo || j.Dynamic != nil || j.SyncCheckStatus == "checking" {
			a.mu.Unlock()
			http.Error(w, "Synchronization member changed; review again", 400)
			return
		}
		if q.Enabled {
			if j.PortablePublicOnly {
				a.mu.Unlock()
				http.Error(w, "Imported plans do not support synchronization capture", 400)
				return
			}
			if j.Status != "paused" && j.Status != "queued" && j.Status != "pending" {
				a.mu.Unlock()
				http.Error(w, "Capture requires a new waiting direct download", 400)
				return
			}
			if j.Done > 0 || !syncDurableSourceEligible(j.URL) || (j.Referrer != "" && !syncDurableSourceEligible(j.Referrer)) {
				a.mu.Unlock()
				http.Error(w, "Synchronization source is not eligible for capture", 400)
				return
			}
		}
		rollback := a.stateRollback()
		oldEvidence := a.state.SyncEvidence
		j.SyncCaptureRequested = q.Enabled
		j.SyncCaptureStatus = "not-captured"
		j.SyncCheckStatus = ""
		updated := make(map[string]sailSyncVerifiedBaseline)
		for id, v := range oldEvidence {
			if id != j.ID {
				updated[id] = v
			}
		}
		a.state.SyncEvidence = updated
		if e := a.save(); e != nil {
			rollback()
			a.mu.Unlock()
			http.Error(w, "Synchronization settings could not be saved", 400)
			return
		}
		a.mu.Unlock()
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "check":
		if j.Status != "complete" || j.Running || !j.SyncCaptureRequested || b.Source == "" {
			a.mu.Unlock()
			http.Error(w, "Synchronization member changed; review again", 400)
			return
		}
		expected := settingsToken(b)
		a.mu.Unlock()
		if e := a.checkSyncMember(r.Context(), q.ID, expected); e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	default:
		a.mu.Unlock()
		http.Error(w, errors.New("Invalid synchronization request").Error(), 400)
	}
}
