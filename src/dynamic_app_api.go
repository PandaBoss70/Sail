package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
)

func dynamicJobToken(j *Job) string {
	return settingsToken([]interface{}{j.Dynamic, j.Status, j.Name, j.Folder})
}

// Slow maintenance reserves Running while the App mutex is released. Existing
// scheduler/job mutation checks therefore cannot start or edit this job midway.
func (a *App) dynamicJobAPI(w http.ResponseWriter, r *http.Request) {
	var q struct{ ID, Action, Parent, ExpectedSettingsToken string }
	if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&q); e != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	a.mu.Lock()
	if q.Action == "archives" {
		type archiveView struct {
			dynamicDetachedJob
			Token string
		}
		archives := []archiveView{}
		for _, record := range a.state.DynamicArchives {
			archives = append(archives, archiveView{record, settingsToken(record)})
		}
		a.mu.Unlock()
		jsonOut(w, archives)
		return
	}
	if strings.HasPrefix(q.Action, "archive-") {
		a.dynamicArchiveAction(w, r, q.ID, q.Action, q.Parent, q.ExpectedSettingsToken)
		return
	}
	var j *Job
	for _, candidate := range a.state.Jobs {
		if candidate.ID == q.ID {
			j = candidate
			break
		}
	}
	if j == nil {
		a.mu.Unlock()
		http.Error(w, "Download not found", 400)
		return
	}
	if j.Running || j.Status == "queued" || j.Status == "scheduled" || j.Status == "pending" {
		a.mu.Unlock()
		http.Error(w, "Pause the download before dynamic maintenance", 400)
		return
	}
	if q.ExpectedSettingsToken == "" || q.ExpectedSettingsToken != dynamicJobToken(j) {
		a.mu.Unlock()
		http.Error(w, "Settings changed in another window. Cancel to reload saved values before applying.", 409)
		return
	}
	if q.Action == "enable" {
		e := a.prepareDynamicJob(j)
		a.mu.Unlock()
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}
	if j.Dynamic == nil {
		a.mu.Unlock()
		http.Error(w, "Dynamic mode is not enabled for this job", 400)
		return
	}
	if j.Dynamic.PendingFinal != "" && q.Action != "inspect" && q.Action != "recover-ownership" && q.Action != "retarget-final" && q.Action != "cancel-retarget" {
		a.mu.Unlock()
		http.Error(w, "Finish or cancel the pending destination change before other maintenance", 400)
		return
	}
	if q.Action == "detach" {
		e := a.detachDynamicJob(j)
		a.mu.Unlock()
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}
	if j.Status == "complete" && (q.Action == "abandon-publication" || q.Action == "recover" || q.Action == "retarget-recovery" || q.Action == "retarget-final" || q.Action == "cancel-retarget") {
		a.mu.Unlock()
		http.Error(w, "Completed downloads permit inspection, cleanup, ownership recovery or explicit detach only", 400)
		return
	}
	if q.Action != "inspect" && q.Action != "retained-references" {
		oldRevision := j.Dynamic.Revision
		j.Dynamic.Revision++
		if e := a.save(); e != nil {
			j.Dynamic.Revision = oldRevision
			a.mu.Unlock()
			http.Error(w, e.Error(), 400)
			return
		}
	}
	binding := *j.Dynamic
	j.Running = true
	a.mu.Unlock()
	defer func() { a.mu.Lock(); j.Running = false; a.mu.Unlock() }()
	var result interface{} = map[string]bool{"ok": true}
	var e error
	switch q.Action {
	case "retained-references":
		result, e = listDynamicRetainedReferences(binding.Manifest)
	case "forget-retained-recovery":
		e = forgetDynamicRetainedReference(binding.Manifest, "retained-recovery", q.Parent)
	case "forget-retained-publication":
		e = forgetDynamicRetainedReference(binding.Manifest, "retained-publication", q.Parent)
	case "inspect":
		result, e = inspectPersistentDynamicStorage(r.Context(), binding.Manifest)
	case "recover-ownership":
		e = recoverPersistentDynamicOwnership(binding.Manifest)
	case "recover":
		result, e = recoverDynamicWorkspace(r.Context(), binding.Manifest, q.Parent)
	case "retarget-recovery":
		result, e = retargetDynamicRecovery(binding.Manifest, q.Parent)
	case "retarget-final":
		e = a.retargetDynamicJob(j, q.Parent)
	case "cancel-retarget":
		e = a.cancelDynamicRetarget(j)
	case "abandon-publication":
		e = abandonPersistentDynamicPublication(r.Context(), binding.Manifest)
	// Retrying uses the captured destination. A separate new-destination workflow
	// is intentionally not implied by abandoning the publication binding.
	case "cleanup":
		e = cleanupPersistentDynamic(r.Context(), binding.Manifest)
	default:
		e = errors.New("Unknown dynamic maintenance action")
	}
	if e == nil && q.Action == "cleanup" {
		a.mu.Lock()
		old := j.CleanupWarning
		j.CleanupWarning = ""
		if se := a.save(); se != nil {
			j.CleanupWarning = old
			e = se
		}
		a.mu.Unlock()
	}
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	jsonOut(w, result)
}

// Enters with App.mu held, and owns unlocking on every path.
func (a *App) dynamicArchiveAction(w http.ResponseWriter, r *http.Request, id, action, confirmation, token string) {
	index := -1
	for i, record := range a.state.DynamicArchives {
		if record.ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		a.mu.Unlock()
		http.Error(w, "Retained dynamic archive not found", 400)
		return
	}
	record := a.state.DynamicArchives[index]
	if record.Busy {
		a.mu.Unlock()
		http.Error(w, "Retained archive operation is already running", 409)
		return
	}
	if token == "" || token != settingsToken(record) {
		a.mu.Unlock()
		http.Error(w, "Retained archive changed; reload before continuing", 409)
		return
	}
	if action == "archive-restore" {
		if a.hasJob(id) {
			a.mu.Unlock()
			http.Error(w, "Remove the detached list entry before restoring its archive", 400)
			return
		}
		if record.JobSnapshot == nil {
			a.mu.Unlock()
			http.Error(w, "This older archive has no resumable job snapshot; inspect retained paths instead", 400)
			return
		}
		for _, other := range a.state.Jobs {
			if a.jobReservesDestination(other, record.Binding.Final) {
				a.mu.Unlock()
				http.Error(w, "Destination is reserved by another download", 400)
				return
			}
		}
		if _, e := os.Lstat(record.Binding.Final); e == nil {
			value, e := readDynamicWorkspaceManifest(record.Binding.Manifest)
			if e != nil || value.Publication == nil || !value.Publication.Complete {
				a.mu.Unlock()
				http.Error(w, "Destination exists without a completed matching publication; inspect retained data before restoring", 400)
				return
			}
			if e = verifyPublished(r.Context(), record.Binding.Final, &FilePublishReceipt{Size: value.Publication.Size, SHA256: value.Publication.SHA256}); e != nil {
				a.mu.Unlock()
				http.Error(w, e.Error(), 400)
				return
			}
		} else if !os.IsNotExist(e) {
			a.mu.Unlock()
			http.Error(w, e.Error(), 400)
			return
		}
		restored := *record.JobSnapshot
		restored.RetryAt = 0
		restored.RetryCount = 0
		restored.ScheduledAt = 0
		restored.BatchReleaseScheduled = false
		restored.BatchHeld = true
		restored.Running = false
		restored.cancel = nil
		restored.Dynamic = &record.Binding
		oldArchives := a.state.DynamicArchives
		oldJobs := a.state.Jobs
		a.state.DynamicArchives = append(append([]dynamicDetachedJob(nil), oldArchives[:index]...), oldArchives[index+1:]...)
		a.state.Jobs = append(append([]*Job(nil), oldJobs...), &restored)
		e := a.save()
		if e != nil {
			a.state.DynamicArchives = oldArchives
			a.state.Jobs = oldJobs
		}
		a.mu.Unlock()
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}
	if action == "archive-forget" {
		if confirmation != id {
			a.mu.Unlock()
			http.Error(w, "Confirm the exact archive ID to forget references only; no disk space will be freed", 400)
			return
		}
		old := a.state.DynamicArchives
		a.state.DynamicArchives = append(append([]dynamicDetachedJob(nil), old[:index]...), old[index+1:]...)
		e := a.save()
		if e != nil {
			a.state.DynamicArchives = old
		}
		a.mu.Unlock()
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}
	// Control ownership serializes archive operations with any externally held
	// job operation. Keep mutex during lookup only, never during filesystem IO.
	if action != "archive-inspect" {
		oldRevision := a.state.DynamicArchives[index].Revision
		a.state.DynamicArchives[index].Revision++
		if e := a.save(); e != nil {
			a.state.DynamicArchives[index].Revision = oldRevision
			a.mu.Unlock()
			http.Error(w, e.Error(), 400)
			return
		}
	}
	a.state.DynamicArchives[index].Busy = true
	defer func() {
		a.mu.Lock()
		for i := range a.state.DynamicArchives {
			if a.state.DynamicArchives[i].ID == id {
				a.state.DynamicArchives[i].Busy = false
			}
		}
		a.mu.Unlock()
	}()
	a.mu.Unlock()
	var result interface{}
	var e error
	switch action {
	case "archive-inspect":
		result, e = inspectPersistentDynamicStorage(r.Context(), record.Binding.Manifest)
	case "archive-cleanup":
		e = cleanupPersistentDynamic(r.Context(), record.Binding.Manifest)
		result = map[string]bool{"ok": e == nil}
	default:
		e = errors.New("Unknown retained archive action")
	}
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	jsonOut(w, result)
}
