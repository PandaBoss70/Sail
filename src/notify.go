package main

import (
	"strings"
	"sync/atomic"
)

// notificationsHidden mirrors State.HideNotifications for code that runs outside the state lock (window threads).
var notificationsHidden atomic.Bool

// A playlist run is watched until every video it added has finished or failed, then one summary window is shown.
type playlistWatch struct {
	id       string
	token    string
	title    string
	run      *PlaylistRun
	finished bool
	result   PlaylistSummary
}

type PlaylistSummaryFailure struct {
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

type PlaylistSummary struct {
	Title  string                   `json:"title"`
	Done   int                      `json:"done"`
	Failed []PlaylistSummaryFailure `json:"failed"`
}

const maxPlaylistWatches = 20

func isPlaylistJob(j *Job) bool { return strings.HasPrefix(j.RequestID, "playlist:") }

// watchPlaylist is called with a.mu held when a playlist run starts.
func (a *App) watchPlaylist(run *PlaylistRun, token, title string) {
	a.playlistWatches = append(a.playlistWatches, &playlistWatch{id: randomID(8), token: token, title: title, run: run})
	if len(a.playlistWatches) > maxPlaylistWatches {
		a.playlistWatches = a.playlistWatches[len(a.playlistWatches)-maxPlaylistWatches:]
	}
}

// playlistFinishStep runs with a.mu held. When a watched run has finished adding and none of its videos is still waiting
// or running, it shows the summary once.
func (a *App) playlistFinishStep() {
	for _, w := range a.playlistWatches {
		if w.finished || w.run.Running {
			continue
		}
		prefix := "playlist:" + w.token + ":"
		res := PlaylistSummary{Title: w.title, Failed: []PlaylistSummaryFailure{}}
		pending := false
		for _, j := range a.state.Jobs {
			if !strings.HasPrefix(j.RequestID, prefix) {
				continue
			}
			title := j.VideoName
			if title == "" {
				title = j.Name
			}
			switch {
			case j.Running:
				pending = true
			case j.Status == "complete":
				res.Done++
			case j.Status == "error" && j.RetryAt == 0:
				reason := j.Error
				if reason == "" {
					reason = "Download failed."
				}
				res.Failed = append(res.Failed, PlaylistSummaryFailure{title, reason})
			case j.Status == "canceled":
				res.Failed = append(res.Failed, PlaylistSummaryFailure{title, "Canceled."})
			default:
				pending = true
			}
		}
		if pending {
			continue
		}
		for _, f := range w.run.Failed {
			res.Failed = append(res.Failed, PlaylistSummaryFailure{f.Title, f.Reason})
		}
		w.finished = true
		w.result = res
		if res.Done+len(res.Failed) == 0 {
			continue
		}
		id, done, failed, dir := w.id, res.Done, len(res.Failed), a.dir
		show := a.desktop && !a.state.HideCompletion
		go func() {
			if show {
				a.openAuxWindow("playlistdone", id)
			}
			showMainBalloon(nativeText(dir, "Playlist finished"), strings.NewReplacer("{v0}", itoa(done), "{v1}", itoa(failed)).Replace(nativeText(dir, "{v0} done, {v1} failed")))
		}()
	}
}

func (a *App) playlistSummary(id string) (PlaylistSummary, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, w := range a.playlistWatches {
		if w.id == id && w.finished {
			r := w.result
			r.Failed = append([]PlaylistSummaryFailure{}, r.Failed...)
			return r, true
		}
	}
	return PlaylistSummary{}, false
}
