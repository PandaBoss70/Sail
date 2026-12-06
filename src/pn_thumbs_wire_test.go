package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// withPlayerDir points the player-controls folder at a temp folder for the test.
func withPlayerDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := mpvPlayerDir
	mpvPlayerDir = func() string { return dir }
	t.Cleanup(func() { mpvPlayerDir = old })
	return dir
}

// A captured frame is served from the cache only; a missing or odd cache entry means the placeholder.
func TestSiblingThumbCache(t *testing.T) {
	dir := withPlayerDir(t)
	a := &App{}
	if got := a.siblingThumb("abc", 3); got != "" {
		t.Fatalf("no frame yet: %q", got)
	}
	p := thumbCachePath(dir, "abc", 3)
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := a.siblingThumb("abc", 3); got != p {
		t.Fatalf("cached frame: %q", got)
	}
	os.Remove(p)
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := a.siblingThumb("abc", 3); got != "" {
		t.Fatalf("a directory is not a frame: %q", got)
	}
}

// sail-pn.json carries the hover-card frame paths so the skin can pick them up on the next hover.
func TestPnJSONThumbFields(t *testing.T) {
	m := pnJSON(playerExtra{PrevThumb: "/p/sail-thumb-abc-1.bgra", VidCount: 3}, "cur", "prev", "next")
	if m["prev_thumb"] != "/p/sail-thumb-abc-1.bgra" {
		t.Fatalf("prev_thumb: %v", m["prev_thumb"])
	}
	if m["next_thumb"] != "" {
		t.Fatalf("next_thumb must be empty: %v", m["next_thumb"])
	}
}

// The frame comes only from a fully downloaded sibling; a partial file keeps the placeholder.
func TestSiblingVideoOnDisk(t *testing.T) {
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Show"), 0755)
	for _, n := range []string{"Show.E1.mkv", "Show.E2.mkv"} {
		os.WriteFile(filepath.Join(root, "Show", n), make([]byte, 20000), 0644)
	}
	h, err := e.AddFile(buildTorrentFrom(t, filepath.Join(root, "Show")))
	if err != nil {
		t.Fatal(err)
	}
	a := &App{torrents: e}
	names := e.videoNames(h)
	if len(names) != 2 {
		t.Fatal(names)
	}
	// nothing on disk yet: no path, even though the torrent knows both files
	if got := a.siblingVideoOnDisk(h, 0); got != "" {
		t.Fatalf("nothing downloaded: %q", got)
	}
	// seed the data where the engine stores it and let the client check it
	os.MkdirAll(filepath.Join(e.dir, "Show"), 0755)
	for _, n := range []string{"Show.E1.mkv", "Show.E2.mkv"} {
		os.WriteFile(filepath.Join(e.dir, "Show", n), make([]byte, 20000), 0644)
	}
	e.mu.Lock()
	tt := e.find(h)
	e.mu.Unlock()
	if tt == nil {
		t.Fatal("no torrent")
	}
	<-tt.GotInfo()
	if err := tt.VerifyData(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && tt.Files()[0].BytesCompleted() < tt.Files()[0].Length(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	got := a.siblingVideoOnDisk(h, 0)
	want := filepath.Join(e.dir, "Show", "Show.E1.mkv")
	if got != want {
		t.Fatalf("downloaded file path: got %q want %q", got, want)
	}
	// a bad index never resolves
	if got := a.siblingVideoOnDisk(h, 9); got != "" {
		t.Fatalf("bad index: %q", got)
	}
}

// After a capture lands, the rewritten sail-pn.json names the frame file of the sibling.
func TestRefreshPnJSONIncludesCachedThumbs(t *testing.T) {
	dir := withPlayerDir(t)
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Show"), 0755)
	for _, n := range []string{"Show.E1.mkv", "Show.E2.mkv", "Show.E3.mkv"} {
		os.WriteFile(filepath.Join(root, "Show", n), make([]byte, 20000), 0644)
	}
	h, err := e.AddFile(buildTorrentFrom(t, filepath.Join(root, "Show")))
	if err != nil {
		t.Fatal(err)
	}
	a := &App{torrents: e, host: "h", token: "t"}
	names := e.videoNames(h)
	cur := indexOf(names, "Show.E2.mkv")
	e.streams = map[string]*torrentStreamState{h: {File: cur}}
	// a frame exists only for the previous sibling
	prevIdx := indexOf(names, "Show.E1.mkv")
	pp := thumbCachePath(dir, h, prevIdx)
	if err := os.WriteFile(pp, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.refreshPnJSON(h, cur)
	b, err := os.ReadFile(filepath.Join(dir, "sail-pn.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["prev_thumb"] != pp {
		t.Fatalf("prev_thumb: %v", m["prev_thumb"])
	}
	if m["next_thumb"] != "" {
		t.Fatalf("next has no frame yet: %v", m["next_thumb"])
	}
}

// The card data carries the episode mark and summary of each neighbour, and the loading screen's artwork.
func TestPnJSONArtAndEpisodeFields(t *testing.T) {
	m := pnJSON(playerExtra{
		PrevEp: "S01E02", NextEp: "S01E04", PrevPlot: "prev plot", NextPlot: "next plot",
		ArtBG: "/p/bg.bgra", ArtLogo: "/p/logo.bgra",
	}, "cur", "prev", "next")
	for k, want := range map[string]string{
		"prev_ep": "S01E02", "next_ep": "S01E04", "prev_plot": "prev plot", "next_plot": "next plot",
		"art_bg": "/p/bg.bgra", "art_logo": "/p/logo.bgra",
	} {
		if m[k] != want {
			t.Fatalf("%s: got %v want %q", k, m[k], want)
		}
	}
}

// The episode mark comes from the file name and is empty when the name carries none.
func TestEpisodeLabel(t *testing.T) {
	for name, want := range map[string]string{
		"Show.S01E02.1080p.mkv": "S01E02",
		"Show.1x07.mkv":         "S01E07",
		"A.Movie.2019.mkv":      "",
	} {
		if got := episodeLabel(name); got != want {
			t.Fatalf("%s: got %q want %q", name, got, want)
		}
	}
}

// The player's artwork is only ever read from disk: a record whose picture was never fetched has no art, and
// one that was fetched hands back the raw-pixel file beside it.
func TestPlayerArtCachedReadsOnlyFetchedArt(t *testing.T) {
	a := testApp(t)
	hash := "0123456789abcdef0123456789abcdef01234567"
	bgURL := "https://img.example/backdrop.jpg"
	logoURL := "https://img.example/logo.png"
	metaCacheWrite(a.dir, hash, &metaCacheEntry{Meta: &mediaMeta{Title: "T", Poster: "https://img.example/poster.jpg", Background: bgURL, Logo: logoURL}})
	if bg, logo := a.playerArtCached(hash); bg != "" || logo != "" {
		t.Fatalf("nothing fetched yet: %q %q", bg, logo)
	}
	bgFile := metaArtworkPath(a.dir, bgURL) + ".bgra"
	if err := os.MkdirAll(filepath.Dir(bgFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bgFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	bg, logo := a.playerArtCached(hash)
	if bg != bgFile {
		t.Fatalf("backdrop: got %q want %q", bg, bgFile)
	}
	if logo != "" {
		t.Fatalf("logo was never fetched: %q", logo)
	}
}

// A captured frame of a downloaded sibling lands where the card reads it and the card data names it. The
// player binary is faked: the real one is a headless mpv, which this test cannot run.
func TestCapturePnThumbsFillsHoverCards(t *testing.T) {
	dir := withPlayerDir(t)
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Show"), 0755)
	for _, n := range []string{"Show.S01E01.mkv", "Show.S01E02.mkv", "Show.S01E03.mkv"} {
		os.WriteFile(filepath.Join(root, "Show", n), make([]byte, 20000), 0644)
	}
	h, err := e.AddFile(buildTorrentFrom(t, filepath.Join(root, "Show")))
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(e.dir, "Show"), 0755)
	for _, n := range []string{"Show.S01E01.mkv", "Show.S01E02.mkv", "Show.S01E03.mkv"} {
		os.WriteFile(filepath.Join(e.dir, "Show", n), make([]byte, 20000), 0644)
	}
	e.mu.Lock()
	tt := e.find(h)
	e.mu.Unlock()
	<-tt.GotInfo()
	if err := tt.VerifyData(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300; i++ {
		done := true
		for _, f := range tt.Files() {
			if f.BytesCompleted() < f.Length() {
				done = false
			}
		}
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The player binary is faked: it writes one real PNG into the folder it was given.
	frame := filepath.Join(t.TempDir(), "frame.png")
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	var pb bytes.Buffer
	if err := png.Encode(&pb, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(frame, pb.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "fake-mpv.sh")
	body := "#!/bin/sh\nfor a in \"$@\"; do case \"$a\" in --vo-image-out-dir=*) d=\"${a#--vo-image-out-dir=}\";; esac; done\ncp \"" + frame + "\" \"$d/00000001.png\"\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	oldBin := mpvThumbBin
	mpvThumbBin = func() string { return script }
	defer func() { mpvThumbBin = oldBin }()

	a := &App{torrents: e, host: "h", token: "t"}
	names := e.videoNames(h)
	cur := indexOf(names, "Show.S01E02.mkv")
	a.capturePnThumbs(h, cur)
	prevIdx := indexOf(names, "Show.S01E01.mkv")
	want := thumbCachePath(dir, h, prevIdx)
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("no frame for the previous episode: %v", err)
	}
	if _, err := os.Stat(strings.TrimSuffix(want, ".bgra") + ".json"); err != nil {
		t.Fatalf("no size sidecar: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "sail-pn.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["prev_thumb"] != want {
		t.Fatalf("prev_thumb: %v want %q", m["prev_thumb"], want)
	}
	if m["prev_ep"] != "S01E01" || m["next_ep"] != "S01E03" {
		t.Fatalf("episode marks: prev %v next %v", m["prev_ep"], m["next_ep"])
	}
}
