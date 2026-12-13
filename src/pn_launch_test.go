package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// pnPack is a torrent holding three episodes, added to a fresh engine, with the App pointed at it.
func pnPack(t *testing.T) (*App, *torrentEngine, string, []string) {
	t.Helper()
	e := &torrentEngine{dir: t.TempDir(), local: true}
	t.Cleanup(func() { e.Close() })
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Show"), 0o755)
	for _, n := range []string{"Show.E1.mkv", "Show.E2.mkv", "Show.E3.mkv"} {
		if err := os.WriteFile(filepath.Join(root, "Show", n), make([]byte, 20000), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h, err := e.AddFile(buildTorrentFrom(t, filepath.Join(root, "Show")))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp(t)
	a.torrents = e
	a.host, a.token = "127.0.0.1:1", "tok"
	return a, e, h, e.videoNames(h)
}

// fakePlayer puts a stand-in player where Sail looks for mpv and returns the folder it saw. A script that
// records what it was given is the closest this machine gets to the real player: it runs at the exact moment
// the player would start.
func fakePlayer(t *testing.T) (tools string) {
	t.Helper()
	tools = t.TempDir()
	script := "#!/bin/sh\nprintf '%s' \"$@\" > \"$ZZ_ARGS_OUT\"\ncp \"$ZZ_PN_SRC\" \"$ZZ_PN_OUT\" 2>/dev/null\nexit 0\n"
	if err := os.WriteFile(filepath.Join(tools, "mpv"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SAIL_VIDEO_TOOLS", tools)
	return tools
}

// The skin reads sail-pn.json when its script loads, which happens after the player starts. The file therefore
// has to be complete before the player is launched: the stand-in player reads it from inside its own run.
func TestLaunchWritesNeighbourDataBeforePlayerStarts(t *testing.T) {
	dir := withPlayerDir(t)
	pnOut := filepath.Join(t.TempDir(), "player-saw-pn.json")
	argsOut := filepath.Join(t.TempDir(), "player-args.txt")
	fakePlayer(t)
	t.Setenv("ZZ_PN_SRC", filepath.Join(dir, "sail-pn.json"))
	t.Setenv("ZZ_PN_OUT", pnOut)
	t.Setenv("ZZ_ARGS_OUT", argsOut)

	e := &torrentEngine{dir: t.TempDir(), local: true}
	t.Cleanup(func() { e.Close() })
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Show"), 0o755)
	for _, n := range []string{"Show.E1.mkv", "Show.E2.mkv", "Show.E3.mkv"} {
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
	names := e.videoNames(got.Hash)
	if err := a.watchTorrent(got.Hash, indexOf(names, "Show.E2.mkv"), true, "x"); err != nil {
		t.Fatal(err)
	}
	var b []byte
	for i := 0; i < 200; i++ {
		if b, err = os.ReadFile(pnOut); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("the player started before sail-pn.json was readable: %v", err)
	}
	var atLaunch map[string]interface{}
	if err := json.Unmarshal(b, &atLaunch); err != nil {
		t.Fatal(err)
	}
	if atLaunch["single"] != false {
		t.Fatalf("a three-episode pack is not single: %v", atLaunch["single"])
	}
	if atLaunch["has_prev"] != true || atLaunch["has_next"] != true {
		t.Fatalf("both neighbours exist on the middle episode: %v", atLaunch)
	}
	if atLaunch["count"] != float64(3) {
		t.Fatalf("count: %v", atLaunch["count"])
	}
	if atLaunch["prev_name"] != "Show.E1.mkv" || atLaunch["next_name"] != "Show.E3.mkv" {
		t.Fatalf("neighbour names: %v / %v", atLaunch["prev_name"], atLaunch["next_name"])
	}
	if atLaunch["prev_idx"] != float64(1) || atLaunch["next_idx"] != float64(3) {
		t.Fatalf("positions: %v", atLaunch)
	}
	if atLaunch["cur_url"] != "http://127.0.0.1:1/tok/torrent-stream/"+got.Hash+"/"+strconv.Itoa(indexOf(names, "Show.E2.mkv")) {
		t.Fatalf("cur_url: %v", atLaunch["cur_url"])
	}
	// the same file the player was launched with is the one it read
	if args, err := os.ReadFile(argsOut); err == nil && !strings.Contains(string(args), atLaunch["cur_url"].(string)) {
		t.Fatalf("the player was not given the address the file names: %s", args)
	}
}

// The edges and a single video: the data says which arrow is live, and the arrows themselves are always drawn.
func TestPnOrderEdgesAndSingleVideo(t *testing.T) {
	a, _, h, names := pnPack(t)
	// middle: both live
	x := playerExtra{}
	a.pnOrder(&x, h, indexOf(names, "Show.E2.mkv"))
	if x.VidCount != 3 || x.PrevURL == "" || x.NextURL == "" {
		t.Fatalf("middle episode: %+v", x)
	}
	// first: no previous, but a next
	x = playerExtra{}
	a.pnOrder(&x, h, indexOf(names, "Show.E1.mkv"))
	if x.VidCount != 3 || x.PrevURL != "" || x.NextURL == "" || x.PrevName != "" {
		t.Fatalf("first episode: %+v", x)
	}
	// last: no next
	x = playerExtra{}
	a.pnOrder(&x, h, indexOf(names, "Show.E3.mkv"))
	if x.NextURL != "" || x.NextName != "" || x.PrevURL == "" {
		t.Fatalf("last episode: %+v", x)
	}
	// the launch already put a real next address in NextURL; pnOrder must not overwrite it with its marker
	x = playerExtra{NextURL: "http://h/t/torrent-stream-next/abc"}
	a.pnOrder(&x, h, indexOf(names, "Show.E1.mkv"))
	if x.NextURL != "http://h/t/torrent-stream-next/abc" {
		t.Fatalf("the next address was overwritten: %q", x.NextURL)
	}
}

// A rewrite after the player is up (a hop, the artwork, the hover-card frames) is only seen when the skin is told
// to read the file again, so every rewrite says so.
func TestRefreshPnJSONTellsTheSkinToReadAgain(t *testing.T) {
	dir := withPlayerDir(t)
	a, e, h, names := pnPack(t)
	cur := indexOf(names, "Show.E2.mkv")
	e.mu.Lock()
	e.streams = map[string]*torrentStreamState{h: {File: cur}}
	e.mu.Unlock()
	old := playerCommandFn
	defer func() { playerCommandFn = old }()
	var got []string
	playerCommandFn = func(args ...string) { got = append(got, strings.Join(args, " ")) }
	a.refreshPnJSON(h, cur)
	if len(got) != 1 || got[0] != "script-message sail-pn" {
		t.Fatalf("the skin was not told: %v", got)
	}
	b, err := os.ReadFile(filepath.Join(dir, "sail-pn.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["has_prev"] != true || m["has_next"] != true || m["count"] != float64(3) {
		t.Fatalf("rewritten file: %v", m)
	}
}

// The skin draws both arrows on every video and greys out the one whose neighbour does not exist, and it listens
// for Sail saying the file was rewritten.
func TestSkinAlwaysShowsBothArrows(t *testing.T) {
	for _, want := range []string{
		`arrow(50 * s, "prev", neighbour("prev").on, "chevl")`,
		`arrow(w - 50 * s, "next", neighbour("next").on, "chevr")`,
		`mp.register_script_message("sail-pn", function()`,
		"  read_prevnext()\n",
	} {
		if !strings.Contains(mpvSkinLua, want) {
			t.Fatalf("the skin lost %q", want)
		}
	}
	if strings.Contains(mpvSkinLua, "if not pn.single and not state.menu then") {
		t.Fatal("the arrows are still hidden when the torrent holds one video")
	}
	// a disabled arrow is drawn, dim, and takes no click
	if !strings.Contains(mpvSkinLua, `fill(C.text, 0x80)`) {
		t.Fatal("no dim colour for the disabled arrow")
	}
}
