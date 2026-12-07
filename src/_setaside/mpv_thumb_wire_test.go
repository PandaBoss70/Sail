package main

import (
	"encoding/json"
	"os"
	"path/filepath"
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
