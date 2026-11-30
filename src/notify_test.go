package main

import "testing"

func TestPlaylistSummaryAppearsOnceWhenEveryVideoIsFinished(t *testing.T) {
	a := testApp(t)
	a.mu.Lock()
	run := &PlaylistRun{Running: true, Failed: []PlaylistFailure{{Title: "Unreadable", Reason: "Private video."}}}
	a.watchPlaylist(run, "tok", "My list")
	a.state.Jobs = append(a.state.Jobs,
		&Job{ID: "a", RequestID: "playlist:tok:1", Name: "One", Status: "complete"},
		&Job{ID: "b", RequestID: "playlist:tok:2", Name: "Two", Status: "error", Error: "Download failed."},
		&Job{ID: "c", RequestID: "playlist:tok:3", Name: "Three", Status: "queued"},
		&Job{ID: "x", RequestID: "other", Name: "Other", Status: "complete"})
	a.playlistFinishStep()
	if a.playlistWatches[0].finished {
		t.Fatal("summary must wait while the run is still adding videos")
	}
	run.Running = false
	a.playlistFinishStep()
	if a.playlistWatches[0].finished {
		t.Fatal("summary must wait for a video that has not finished")
	}
	a.state.Jobs[2].Status = "complete"
	a.playlistFinishStep()
	if !a.playlistWatches[0].finished {
		t.Fatal("summary should be ready")
	}
	a.mu.Unlock()
	r, ok := a.playlistSummary(a.playlistWatches[0].id)
	if !ok || r.Title != "My list" || r.Done != 2 || len(r.Failed) != 2 {
		t.Fatalf("unexpected summary %+v %v", r, ok)
	}
}
