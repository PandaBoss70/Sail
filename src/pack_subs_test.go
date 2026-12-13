package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// subsPack is a three-episode torrent with one subtitle file per episode, registered so a stream can start.
func subsPack(t *testing.T) (*App, *torrentEngine, string, []string) {
	t.Helper()
	e := &torrentEngine{dir: t.TempDir(), local: true}
	t.Cleanup(func() { e.Close() })
	e.mu.Lock()
	e.set.CacheGB = 1
	e.mu.Unlock()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Show"), 0o755)
	for _, n := range []string{
		"Show.S03E01.mkv", "Show.S03E02.mkv", "Show.S03E03.mkv",
		"Show.S03E01.ar.srt", "Show.S03E02.ar.srt", "Show.S03E03.ar.srt",
	} {
		if err := os.WriteFile(filepath.Join(root, "Show", n), make([]byte, 20000), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.Inspect("", buildTorrentFrom(t, filepath.Join(root, "Show")))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp(t)
	a.torrents = e
	a.host, a.token = "127.0.0.1:1", "tok"
	a.mu.Lock()
	a.state.TorrentCfg.SubLang, a.state.TorrentCfg.SubLang2 = "ar", ""
	a.mu.Unlock()
	return a, e, got.Hash, e.videoNames(got.Hash)
}

// readPanel is what the skin reads: the language rows and the torrent's own files for the panel.
func readPanel(t *testing.T, dir string) struct {
	UserLangs    []string     `json:"user_langs"`
	TorrentFiles []mpvSubFile `json:"torrent_files"`
	Online       map[string][]mpvSubOnline
	Note         string `json:"note"`
} {
	t.Helper()
	var m struct {
		UserLangs    []string     `json:"user_langs"`
		TorrentFiles []mpvSubFile `json:"torrent_files"`
		Online       map[string][]mpvSubOnline
		Note         string `json:"note"`
	}
	b, err := os.ReadFile(filepath.Join(dir, "sail-subs.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// A pack offers the episode on screen its own subtitle files, never every episode's files at once.
func TestSubFilesForVideoKeepsTheEpisodesOwnFiles(t *testing.T) {
	names := []string{
		"Show/Show.S03E01.mkv", "Show/Show.S03E02.mkv",
		"Show/Show.S03E01.ar.srt", "Show/Show.S03E02.ar.srt", "Show/Show.S03.en.srt",
	}
	got := subFilesForVideo(names, "Show/Show.S03E02.mkv")
	var have []string
	for _, f := range got {
		have = append(have, filepath.Base(f.Name))
	}
	joined := strings.Join(have, ",")
	if !strings.Contains(joined, "Show.S03E02.ar.srt") {
		t.Fatalf("the episode's own file is missing: %v", have)
	}
	if strings.Contains(joined, "Show.S03E01.ar.srt") {
		t.Fatalf("the previous episode's file is offered: %v", have)
	}
	// a subtitle named for the season covers every episode of it
	if !strings.Contains(joined, "Show.S03.en.srt") {
		t.Fatalf("a season-wide subtitle was dropped: %v", have)
	}
	// the marker, not only the name: 3x02 is the same episode as S03E02
	other := []string{"Show/Show.S03E02.mkv", "Show/Show.3x02.ar.srt", "Show/Show.3x03.ar.srt"}
	got = subFilesForVideo(other, "Show/Show.S03E02.mkv")
	if len(got) != 1 || filepath.Base(got[0].Name) != "Show.3x02.ar.srt" {
		t.Fatalf("episode marks: %+v", got)
	}
}

// The launch call for a pack fills the panel with the language rows and the episode's files.
func TestPackPanelRowsFollowTheEpisodeAtLaunch(t *testing.T) {
	dir := withPlayerDir(t)
	a, _, h, names := subsPack(t)
	cur := indexOf(names, "Show.S03E02.mkv")
	langs, files := a.playerSubExtra(h, cur)
	if strings.Join(langs, ",") != "Arabic" {
		t.Fatalf("language rows: %v", langs)
	}
	if len(files) != 1 || filepath.Base(files[0].Name) != "Show.S03E02.ar.srt" {
		t.Fatalf("episode files: %+v", files)
	}
	if err := writeSubPanelNow(dir, langs, files); err != nil {
		t.Fatal(err)
	}
	m := readPanel(t, dir)
	if strings.Join(m.UserLangs, ",") != "Arabic" || len(m.TorrentFiles) != 1 {
		t.Fatalf("panel file: %+v", m)
	}
}

// A hop to the next episode puts that episode's rows in the panel and searches for it, and the skin is told to
// read the file again.
func TestHopStartsTheEpisodesOwnSubtitleSearch(t *testing.T) {
	dir := withPlayerDir(t)
	a, e, h, names := subsPack(t)
	saveSubKeys(a.dir, subKeys{SubDL: "dlkey12345"})
	e.mu.Lock()
	e.streams = map[string]*torrentStreamState{h: {File: indexOf(names, "Show.S03E01.mkv"), Temp: true}}
	e.mu.Unlock()
	old := searchSubtitles
	defer func() { searchSubtitles = old }()
	var mu sync.Mutex
	var asked []string
	searchSubtitles = func(ctx context.Context, keys subKeys, file, lang string) ([]subCand, error) {
		mu.Lock()
		asked = append(asked, file)
		mu.Unlock()
		name := strings.TrimSuffix(filepath.Base(file), ".mkv") + ".ar.srt"
		return []subCand{{Service: "SubDL", Lang: lang, Name: name}}, nil
	}
	oldCmd := playerCommandFn
	defer func() { playerCommandFn = oldCmd }()
	var cmds []string
	playerCommandFn = func(args ...string) { cmds = append(cmds, strings.Join(args, " ")) }

	w := httptest.NewRecorder()
	a.torrentStreamNextHTTP(w, httptest.NewRequest("GET", "/tok/torrent-stream-next/"+h, nil), "torrent-stream-next/"+h)
	if w.Code != 302 {
		t.Fatalf("the hop did not redirect: %d", w.Code)
	}
	var m map[string]interface{}
	var online map[string][]mpvSubOnline
	for i := 0; i < 200; i++ {
		b, err := os.ReadFile(filepath.Join(dir, "sail-subs.json"))
		if err == nil {
			_ = json.Unmarshal(b, &m)
			if o, ok := m["online"].(map[string]interface{}); ok && len(o) > 0 {
				var panel struct {
					Online map[string][]mpvSubOnline
				}
				_ = json.Unmarshal(b, &panel)
				online = panel.Online
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	gotAsked := append([]string(nil), asked...)
	mu.Unlock()
	if len(gotAsked) != 1 || gotAsked[0] != "Show.S03E02.mkv" {
		t.Fatalf("the search asked for %v, not the episode the player is on", gotAsked)
	}
	if len(online["Arabic"]) != 1 || online["Arabic"][0].Name != "Show.S03E02.ar.srt" {
		t.Fatalf("the panel's results are not the new episode's: %+v", online)
	}
	ss := getSubSession(h)
	if ss == nil || ss.File != "Show.S03E02.mkv" {
		t.Fatalf("the session still holds another episode: %+v", ss)
	}
	if !strings.Contains(strings.Join(cmds, "|"), "script-message sail-subs") {
		t.Fatalf("the skin was never told to read the panel again: %v", cmds)
	}
}

// A service that cannot be reached says so in the panel instead of leaving the column empty.
func TestPanelSaysWhenTheServiceCannotBeReached(t *testing.T) {
	dir := withPlayerDir(t)
	a, _, h, names := subsPack(t)
	saveSubKeys(a.dir, subKeys{SubDL: "dlkey12345"})
	old := searchSubtitles
	defer func() { searchSubtitles = old }()
	searchSubtitles = func(ctx context.Context, keys subKeys, file, lang string) ([]subCand, error) {
		return nil, errSubUnreachable
	}
	a.streamSubtitlesLive(h, names[indexOf(names, "Show.S03E02.mkv")], []string{"Arabic"}, nil)
	m := readPanel(t, dir)
	if m.Note != "unreachable" {
		t.Fatalf("the panel says %q, not that the service could not be reached", m.Note)
	}
	if !strings.Contains(mpvSkinLua, "The subtitle service could not be reached - press U to search again") {
		t.Fatal("the skin has no row for an unreachable service")
	}
}

// One episode's downloaded subtitle is not another's, even when both results carry the same name.
func TestSubtitleCacheKeySeparatesEpisodes(t *testing.T) {
	if subFileKey("Show.S03E01.mkv") == subFileKey("Show.S03E02.mkv") {
		t.Fatal("two episodes share one cache key")
	}
	if subFileKey("Show.S03E01.mkv") != subFileKey("show.s03e01.mkv") {
		t.Fatal("the same file must keep one key")
	}
}
