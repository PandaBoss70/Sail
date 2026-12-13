package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The panel's language rows must not wait on a provider: the first write of the panel file carries the user's
// languages and the torrent's subtitle files, and no online results. The skin draws one row per language from
// that file, so this is what makes the rows appear the moment the player opens.
func TestWriteSubPanelNowListsRowsBeforeAnySearch(t *testing.T) {
	dir := t.TempDir()
	langs := []string{"Arabic", "English"}
	files := []mpvSubFile{{Name: "Movie/movie.ar.srt", Lang: "Arabic", Fmt: "SRT", Idx: 2}}
	if err := writeSubPanelNow(dir, langs, files); err != nil {
		t.Fatalf("writeSubPanelNow: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "sail-subs.json"))
	if err != nil {
		t.Fatalf("the panel file was not written: %v", err)
	}
	var got struct {
		UserLangs    []string                  `json:"user_langs"`
		TorrentFiles []mpvSubFile              `json:"torrent_files"`
		Online       map[string][]mpvSubOnline `json:"online"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("the panel file is not readable: %v (%s)", err, b)
	}
	if len(got.UserLangs) != 2 || got.UserLangs[0] != "Arabic" || got.UserLangs[1] != "English" {
		t.Fatalf("the language rows are not in the first write: %v", got.UserLangs)
	}
	if len(got.TorrentFiles) != 1 || got.TorrentFiles[0].Name != "Movie/movie.ar.srt" {
		t.Fatalf("the torrent's subtitle files are not in the first write: %v", got.TorrentFiles)
	}
	if len(got.Online) != 0 {
		t.Fatalf("the first write must carry no online results, got %v", got.Online)
	}
}

// The first write replaces whatever the previous player session left behind, so a stale language list or stale
// online results cannot survive into a new playback.
func TestWriteSubPanelNowReplacesThePreviousSessionsFile(t *testing.T) {
	dir := t.TempDir()
	stale := map[string][]mpvSubOnline{"English": {{Name: "old.srt", Note: "SubDL", Fmt: "SRT", ID: 1}}}
	if err := writeMpvSubsFileNote(dir, []string{"English"}, nil, stale, "none"); err != nil {
		t.Fatalf("preparing the stale file: %v", err)
	}
	if err := writeSubPanelNow(dir, []string{"Arabic"}, nil); err != nil {
		t.Fatalf("writeSubPanelNow: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "sail-subs.json"))
	if err != nil {
		t.Fatalf("reading the panel file: %v", err)
	}
	var got struct {
		UserLangs []string                  `json:"user_langs"`
		Online    map[string][]mpvSubOnline `json:"online"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("the panel file is not readable: %v (%s)", err, b)
	}
	if len(got.UserLangs) != 1 || got.UserLangs[0] != "Arabic" {
		t.Fatalf("the new playback's languages are not the ones written: %v", got.UserLangs)
	}
	if len(got.Online) != 0 {
		t.Fatalf("the previous session's online results survived: %v", got.Online)
	}
}
