package main

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"
)

func (a *App) jobFolder(j *Job) string {
	if j.Folder != "" {
		return j.Folder
	}
	return a.state.Folder
}
func (a *App) hasJob(id string) bool {
	for _, j := range a.state.Jobs {
		if j.ID == id {
			return true
		}
	}
	return false
}

// Caller holds mu. The dialog process never starts another engine or loads a key.
func (a *App) openAuxWindow(kind, id string) error {
	if !a.desktop || runtime.GOOS != "windows" {
		return nil
	}
	if kind != "preflight" && kind != "progress" && kind != "quality" && kind != "complete" && kind != "playlistdone" && kind != "torrentadd" && kind != "watch" {
		return errors.New("invalid window")
	}
	// PathEscape, not QueryEscape: the window id is read back with url.PathUnescape in auxAddressParts, and a
	// QueryEscape round trip turns a space into "+" so the window could never be found again to be closed.
	address := "http://" + a.host + "/" + a.token + "/#" + kind + "=" + url.PathEscape(id)
	// The window opens inside this process, on its own thread, like the main window. A separate program per window
	// could stay blank on some machines.
	dir := a.dir
	if kind == "watch" {
		// The player waits for this before it launches (see watchTorrentWithSub), so the card is on screen first.
		resetWatchCardShown()
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				sailLogC("WINDOW", "%s window: panic %v\n%s", kind, r, debug.Stack())
			}
			// The window is gone, however it ended, so the video it was showing must not keep blocking later ones.
			if kind == "quality" {
				a.clearPendingVideoView(id)
			}
		}()
		sailLogC("WINDOW", "opening %s window in this process", kind)
		if e := runDesktop(address, dir, false); e != nil {
			sailLogC("WINDOW", "%s window ended with an error: %v", kind, e)
		}
	}()
	return nil
}
func (a *App) prepareDownload(w http.ResponseWriter, raw, name, requestID string, browserHints ...*BrowserMetadata) {
	a.prepareDownloadPresentation(w, raw, name, requestID, browserHints, true, "", "", "")
}
func (a *App) prepareDownloadPresentation(w http.ResponseWriter, raw, name, requestID string, browserHints []*BrowserMetadata, show bool, source, folder, queue string) {
	a.prepareDownloadCredential(w, raw, name, requestID, browserHints, show, source, folder, queue, "")
}

// credentialID is a saved-login id already checked against this address; empty means no login.
func (a *App) prepareDownloadCredential(w http.ResponseWriter, raw, name, requestID string, browserHints []*BrowserMetadata, show bool, source, folder, queue, credentialID string) {
	if e := validateURL(strings.TrimSpace(raw)); e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	if requestID != "" {
		for _, j := range a.state.Jobs {
			if j.RequestID == requestID {
				jsonOut(w, map[string]string{"id": j.ID})
				return
			}
		}
	}
	if len(a.state.Jobs) > 2000 {
		http.Error(w, "List is full. Remove old entries first.", 400)
		return
	}
	u, _ := url.Parse(strings.TrimSpace(raw))
	if strings.TrimSpace(name) == "" {
		name, _ = url.PathUnescape(filepath.Base(u.Path))
	}
	j := &Job{ID: randomID(8), URL: strings.TrimSpace(raw), Name: safeName(name), Status: "pending", Folder: a.nextDownloadFolder(), Total: -1, RequestID: requestID, Source: "Sail direct", QueueID: "main", Decision: "awaiting"}
	if requestID == "" {
		j.UserAgent = manualUserAgent(a.state.ManualUserAgent)
	}
	j.CredentialID = credentialID
	j.PreserveServerDate = a.state.PreserveServerDate
	j.Proxy = a.state.DownloadProxy
	j.TempFolder = a.state.TemporaryFolder
	a.suggestJobCategory(j, true)
	if len(browserHints) > 0 && browserHints[0] != nil {
		j.BrowserMetadata = browserHints[0]
	}
	ruleSize := int64(-1)
	if j.BrowserMetadata != nil {
		ruleSize = j.BrowserMetadata.TotalBytes
	}
	a.applySmartRules(j, ruleSize, folder != "", queue != "")
	if requestID != "" {
		j.Source = "Browser handoff"
	}
	if len(browserHints) > 0 {
		j.BrowserMetadata = browserHints[0]
		if browserHints[0] != nil {
			j.Referrer = browserHints[0].Referrer
		}
	}
	if source != "" {
		j.Source = source
	}
	if folder != "" {
		j.Folder = folder
	}
	if queue != "" {
		j.QueueID = queue
	}
	a.state.Jobs = append(a.state.Jobs, j)
	if e := a.save(); e != nil {
		a.state.Jobs = a.state.Jobs[:len(a.state.Jobs)-1]
		http.Error(w, e.Error(), 400)
		return
	}
	// "Show start dialog" off: a browser-captured download starts without the dialog, exactly as the dialog's Start button would.
	// Any refusal (existing file, name already used, unsaved state) leaves it pending and the dialog opens as usual.
	// It never un-pauses a paused main queue and never starts a queue that is stopped: in those cases the dialog opens instead.
	if q := a.queueByID(j.QueueID); show && a.state.SkipStartDialog && q != nil && q.Running && (q.ID != "main" || !a.state.QueuePaused) && (strings.HasPrefix(requestID, "browser-") || strings.HasPrefix(requestID, "link-")) {
		rec := &quietResponse{h: http.Header{}}
		a.decideDownload(rec, j.ID, "start", j.Folder, j.Name, 0, j.QueueID)
		if rec.code == 0 || rec.code == 200 {
			jsonOut(w, map[string]string{"id": j.ID})
			return
		}
	}
	if e := func() error {
		if show {
			return a.openAuxWindow("preflight", j.ID)
		}
		return nil
	}(); e != nil {
		j.Error = "Could not open separate dialog. Open Review in Sail: " + e.Error()
		a.save()
	}
	jsonOut(w, map[string]string{"id": j.ID})
}

// quietResponse collects the result of an internal decision call so a caller can look at the status instead of replying.
type quietResponse struct {
	h    http.Header
	code int
}

func (q *quietResponse) Header() http.Header         { return q.h }
func (q *quietResponse) Write(b []byte) (int, error) { return len(b), nil }
func (q *quietResponse) WriteHeader(c int)           { q.code = c }

func (a *App) decideDownload(w http.ResponseWriter, id, action, folder, name string, at int64, queueID string, reviewFields ...*string) {
	a.decideDownloadQueueEffect(w, id, action, folder, name, at, queueID, false, false, reviewFields...)
}
func (a *App) decideDownloadQueueEffect(w http.ResponseWriter, id, action, folder, name string, at int64, queueID string, holdOnlyThis, startWholeQueue bool, reviewFields ...*string) {
	fail := func(e error) { http.Error(w, e.Error(), 400) }
	for _, j := range a.state.Jobs {
		if j.ID != id {
			continue
		}
		if j.Status != "pending" {
			fail(errors.New("This download has already been reviewed"))
			return
		}
		if action == "cancel" || action == "browser" {
			old := *j
			j.Status = "canceled"
			j.Decision = action
			j.Error = ""
			if e := a.save(); e != nil {
				*j = old
				fail(e)
				return
			}
			jsonOut(w, map[string]string{"id": j.ID})
			return
		}
		if action != "start" && action != "schedule" && action != "queue" {
			fail(errors.New("Choose start, queue, schedule, or cancel"))
			return
		}
		// A rule with a start window decides when the download may begin: outside the window it is scheduled for the
		// next opening, inside it starts as asked.
		if action == "start" && !startWholeQueue && j.RuleFrom != "" {
			if next, wait := ruleStartWait(j.RuleFrom, j.RuleTo, time.Now()); wait {
				action = "schedule"
				at = next.Unix()
			}
		}
		description := j.Description
		if len(reviewFields) > 1 && reviewFields[1] != nil {
			description = *reviewFields[1]
		}
		if e := validateDownloadDescription(description); e != nil {
			fail(e)
			return
		}
		categoryID := j.CategoryID
		if len(reviewFields) > 0 && reviewFields[0] != nil {
			categoryID = *reviewFields[0]
		}
		if categoryID != "" && a.categoryByID(categoryID) == nil {
			fail(errors.New("Category not found"))
			return
		}
		queue := a.queueByID(queueID)
		if queue == nil {
			fail(errors.New("Queue not found"))
			return
		}
		folder = strings.TrimSpace(folder)
		explicitFolder := folder != ""
		if folder == "" {
			if c := a.categoryByID(categoryID); c != nil && c.Folder != "" {
				folder = c.Folder
			} else {
				folder = queue.Folder
			}
		}
		if !filepath.IsAbs(folder) {
			fail(errors.New("Choose an absolute destination folder"))
			return
		}
		name = safeName(name)
		if name == "download.bin" && strings.TrimSpace(j.Name) != "" && strings.TrimSpace(name) == "" {
			name = j.Name
		}
		dest := filepath.Join(folder, name)
		if j.Dynamic != nil && filepath.Clean(dest) != filepath.Clean(j.Dynamic.Final) {
			fail(errors.New("Dynamic destination is bound. Use dynamic publication retarget controls"))
			return
		}
		// An entry that is still writing there keeps its data: Overwrite removes what is at the destination, and
		// that would be another download's partial file.
		for _, other := range a.state.Jobs {
			if other.ID != j.ID && other.Running && a.jobReservesDestination(other, dest) {
				fail(errors.New("Another entry is downloading to that destination. Choose another filename"))
				return
			}
		}
		replaceDest := false
		if info, e := os.Stat(dest); e == nil {
			if !a.overwriteOnce || !info.Mode().IsRegular() {
				fail(errors.New("A file already exists there. Choose another filename"))
				return
			}
			replaceDest = true
		} else if !os.IsNotExist(e) {
			fail(e)
			return
		}
		// Another entry may hold this destination. With no choice the review window refuses it; with Overwrite the
		// entry that has not started yet is cancelled so this one can take the name.
		var replaced *Job
		var oldReplaced Job
		for _, other := range a.state.Jobs {
			if other.ID == j.ID || !a.jobReservesDestination(other, dest) {
				continue
			}
			if !a.overwriteOnce {
				fail(errors.New("Another entry uses that destination. Choose another filename"))
				return
			}
			if other.Status == "complete" || other.Status == "seeding" || other.Status == "finalizing" || other.Status == "checking" || other.Status == "incomplete" || other.Status == "stalled" {
				fail(errors.New("Another entry is still working on that destination. Choose another filename"))
				return
			}
			replaced = other
			oldReplaced = *other
			break
		}
		if action == "schedule" && at <= time.Now().Unix() {
			fail(errors.New("Choose a future date and time"))
			return
		}
		if e := os.MkdirAll(folder, 0700); e != nil {
			fail(e)
			return
		}
		// The user chose Overwrite, but the existing file is not removed here: a queued or
		// scheduled download may fail or be cancelled long before it finishes, and the old
		// file must survive until the new one is actually published. The choice is recorded
		// on the job (OverwriteDestination) and publish replaces the file at the last moment.
		rollbackCLI := a.stateRollback()
		old := *j
		if replaced != nil {
			// The user chose Overwrite: the earlier entry gives up the destination instead of writing over this one.
			replaced.Status = "canceled"
			replaced.Decision = "cancel"
			replaced.Error = "Replaced by another entry with the same destination."
			replaced.RetryAt = 0
			replaced.RetryCount = 0
			replaced.BatchReleaseScheduled = false
		}
		category := a.categoryByID(categoryID)
		oldCategoryFolder := ""
		if category != nil {
			oldCategoryFolder = category.Folder
			if category.RememberLastFolder && explicitFolder {
				category.Folder = folder
			}
		}
		oldLastFolder := a.state.LastDownloadFolder
		oldRecent := a.state.RecentFolders
		oldQueueRunning := queue.Running
		oldQueuePaused := a.state.QueuePaused
		j.Description = description
		j.CategoryID = categoryID
		j.QueueID = queue.ID
		j.OverwriteDestination = replaceDest
		j.Name = name
		if j.IsVideo {
			j.VideoName = videoBaseName(name)
		}
		j.Folder = folder
		a.state.LastDownloadFolder = folder
		a.state.RecentFolders = recentFoldersWith(a.state.RecentFolders, folder)
		j.Error = ""
		j.Decision = "accepted"
		j.Status = "queued"
		j.ScheduledAt = 0
		if action == "schedule" {
			j.Status = "scheduled"
			j.ScheduledAt = at
		} else if action == "queue" && holdOnlyThis {
			j.BatchHeld = true
		} else if action == "queue" {
			queue.Running = false
			if queue.ID == "main" {
				a.state.QueuePaused = true
			}
		} else if action == "start" {
			if startWholeQueue {
				disableQueueRecurring(queue)
				clearScheduledBatch(a, queue.ID)
				queue.StartAt = 0
				for _, other := range a.state.Jobs {
					if other.QueueID == queue.ID {
						other.BatchHeld = false
					}
				}
			}
			queue.Running = true
			if queue.ID == "main" {
				a.state.QueuePaused = false
			}
		}
		oldHistory := a.state.ManualURLHistory
		a.rememberManualURL(j)
		if e := a.save(); e != nil {
			*j = old
			if replaced != nil {
				*replaced = oldReplaced
			}
			a.state.ManualURLHistory = oldHistory
			if category != nil {
				category.Folder = oldCategoryFolder
			}
			a.state.LastDownloadFolder = oldLastFolder
			a.state.RecentFolders = oldRecent
			queue.Running = oldQueueRunning
			a.state.QueuePaused = oldQueuePaused
			if startWholeQueue {
				rollbackCLI()
			}
			fail(e)
			return
		}
		if action == "start" {
			j.startRequested = time.Now()
			sailLogC("WINDOW", "review: Start pressed for a download")
		}
		if action == "start" && !a.state.HideProgressOnStart {
			if e := a.openAuxWindow("progress", j.ID); e != nil {
				j.Error = "Separate progress window could not open. Progress remains in Sail."
			}
		}
		jsonOut(w, map[string]string{"id": j.ID})
		return
	}
	fail(errors.New("Download not found"))
}

// Remove records only. Never unlink user files, partial data or running jobs.
func (a *App) removeEntries(id string, all bool) error {
	for _, j := range a.state.Jobs {
		if all || j.ID == id {
			if e := validateDynamicEntryRemoval(j); e != nil {
				return e
			}
		}
		if (all || j.ID == id) && (j.Running || j.Status == "queued" || j.Status == "scheduled" || j.Status == "pending") {
			return errors.New("Pause or cancel active, queued, scheduled and pending downloads before removing entries. No entries or files were removed.")
		}
	}
	old := a.state.Jobs
	keep := make([]*Job, 0, len(old))
	found := false
	for _, j := range old {
		if all || j.ID == id {
			found = true
		} else {
			keep = append(keep, j)
		}
	}
	if !found && !all {
		return errors.New("Download not found")
	}
	oldEarlier := a.state.EarlierPartials
	var removedJobs []*Job
	for _, j := range old {
		if all || j.ID == id {
			removedJobs = append(removedJobs, j)
		}
	}
	a.recordEarlierPartials(removedJobs)
	oldEvidence := a.state.SyncEvidence
	retained := make(map[string]sailSyncVerifiedBaseline)
	for _, j := range keep {
		if v, ok := oldEvidence[j.ID]; ok {
			retained[j.ID] = v
		}
	}
	a.state.SyncEvidence = retained
	a.state.Jobs = keep
	if e := a.save(); e != nil {
		a.state.Jobs = old
		a.state.SyncEvidence = oldEvidence
		a.state.EarlierPartials = oldEarlier
		return e
	}
	return nil
}

// clearPendingVideoView frees the waiting video when the window that showed it has ended. Only the window that owns
// the slot may free it, so a newer candidate is never dropped by an older window closing late.
func (a *App) clearPendingVideoView(id string) {
	a.videoPendingMu.Lock()
	defer a.videoPendingMu.Unlock()
	if a.pendingVideoView == id {
		a.pendingVideoURL, a.pendingVideoTitle, a.pendingVideoView = "", "", ""
	}
}

// clearPendingVideoURL frees the waiting candidate once it has been consumed (a format was chosen and the
// download entry exists). Without this the candidate kept blocking every later video until the quality window
// happened to close, even though its work was done. Only an exact address match frees it, so choosing a format
// for one video never drops a different candidate that arrived meanwhile.
func (a *App) clearPendingVideoURL(url string) {
	if url == "" {
		return
	}
	a.videoPendingMu.Lock()
	defer a.videoPendingMu.Unlock()
	if a.pendingVideoURL == url {
		a.pendingVideoURL, a.pendingVideoTitle, a.pendingVideoView = "", "", ""
	}
}

// clearPendingVideoFailed frees the waiting candidate when its own quality window could not list any formats
// for it (unsupported site, no playable formats, tool failure). The window stays open showing the error and the
// address, so the user can retry there, but the dead candidate no longer refuses the next video sent from the
// browser. The view id must match: a manual inspection in the main window, or a stale window, must not free a
// candidate another window is showing.
func (a *App) clearPendingVideoFailed(view, url string) {
	if view == "" || url == "" {
		return
	}
	a.videoPendingMu.Lock()
	defer a.videoPendingMu.Unlock()
	if a.pendingVideoView == view && a.pendingVideoURL == url {
		a.pendingVideoURL, a.pendingVideoTitle, a.pendingVideoView = "", "", ""
	}
}
