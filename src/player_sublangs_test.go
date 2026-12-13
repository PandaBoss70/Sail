package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The panel's LANGUAGES column shows display names, and the online results are grouped under the same
// names, so the settings must come out as names and not as codes.
func TestSubLangsFromCfgUsesPanelNames(t *testing.T) {
	cfg := TorrentSettings{SubLang: "ar", SubLang2: "en", SubLang3: "ar"}
	if got := strings.Join(subLangsFromCfg(cfg), ","); got != "Arabic,English" {
		t.Fatalf("got %q", got)
	}
	if got := strings.Join(subLangsFromCfg(TorrentSettings{}), ","); got != "English" {
		t.Fatalf("empty settings should fall back to English, got %q", got)
	}
	if got := strings.Join(subLangsFromCfg(TorrentSettings{SubLang: "zz", SubLang2: "fr"}), ","); got != "English,French" {
		t.Fatalf("invalid code should fall back to English, got %q", got)
	}
}

// The torrent's own subtitle files are what the panel shows under "From the torrent" and under a language.
func TestSubFilesFromListsTorrentSubtitles(t *testing.T) {
	names := []string{
		"Movie.2019.1080p.mkv",
		"Subs/Movie.2019.ar.srt",
		"cover.jpg",
		"Subs/Movie.2019.en.ass",
		"readme.nfo",
	}
	got := subFilesFrom(names)
	if len(got) != 2 {
		t.Fatalf("want 2 subtitle files, got %d: %+v", len(got), got)
	}
	if got[0].Name != "Subs/Movie.2019.ar.srt" || got[0].Lang != "Arabic" || got[0].Fmt != "SRT" || got[0].Idx != 1 {
		t.Fatalf("first: %+v", got[0])
	}
	if got[1].Name != "Subs/Movie.2019.en.ass" || got[1].Lang != "English" || got[1].Fmt != "ASS" || got[1].Idx != 3 {
		t.Fatalf("second: %+v", got[1])
	}
	if len(subFilesFrom([]string{"a.mkv", "b.mp4"})) != 0 {
		t.Fatal("a torrent with no subtitles should list none")
	}
}

// What the skin reads at launch: the panel file must carry the language rows, or the panel shows only
// Off, Embedded, Loaded and From the torrent.
func TestPanelFileCarriesLanguageRows(t *testing.T) {
	dir := t.TempDir()
	cfg := TorrentSettings{SubLang: "ar", SubLang2: "en"}
	files := subFilesFrom([]string{"Movie.2019.1080p.mkv", "Subs/Movie.2019.ar.srt"})
	if err := writeMpvSubsFileNote(dir, subLangsFromCfg(cfg), files, nil, ""); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "sail-subs.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		UserLangs    []string     `json:"user_langs"`
		TorrentFiles []mpvSubFile `json:"torrent_files"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if strings.Join(m.UserLangs, ",") != "Arabic,English" {
		t.Fatalf("panel languages %q", strings.Join(m.UserLangs, ","))
	}
	if len(m.TorrentFiles) != 1 || m.TorrentFiles[0].Lang != "Arabic" {
		t.Fatalf("panel torrent files %+v", m.TorrentFiles)
	}
}

// The regression was an unwired field: the player was started with no languages at all. This is the call
// the player launch makes.
func TestPlayerSubExtraFillsPanelLanguages(t *testing.T) {
	a := testApp(t)
	a.mu.Lock()
	a.state.TorrentCfg.SubLang, a.state.TorrentCfg.SubLang2, a.state.TorrentCfg.SubLang3 = "ar", "en", ""
	a.mu.Unlock()
	langs, _ := a.playerSubExtra("0123456789abcdef0123456789abcdef01234567", 0)
	if strings.Join(langs, ",") != "Arabic,English" {
		t.Fatalf("player started with languages %q", strings.Join(langs, ","))
	}
}
