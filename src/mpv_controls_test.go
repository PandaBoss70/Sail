package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNextVideoIndexNaturalOrder(t *testing.T) {
	names := []string{"S/Show.E10.mkv", "S/Show.E2.mkv", "S/readme.txt", "S/Show.E1.mp4", "S/Show.E2.srt"}
	cur := 3 // E1
	want := []int{1, 0, -1}
	for _, w := range want {
		got := nextVideoIndex(names, cur)
		if got != w {
			t.Fatalf("from %d got %d want %d", cur, got, w)
		}
		if got < 0 {
			break
		}
		cur = got
	}
	if nextVideoIndex(names, 2) != -1 {
		t.Fatal("a non-video file has no next episode")
	}
}

func TestMpvControlsFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "player")
	in, lua, skin, err := writeMpvControls(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(in)
	for _, k := range []string{"a script-message sail-aspect next", "n script-message sail-next", "SPACE cycle pause", "f cycle fullscreen", "4 add brightness 4", "b script-message sail-picture-reset"} {
		if !strings.Contains(string(b), k) {
			t.Fatalf("input.conf lacks %q", k)
		}
	}
	// Left and Right belong to the skin alone. A second binding here is what made one key press seek through a
	// path that showed mpv's own text instead of the Sail flash.
	if strings.Contains(string(b), "sail-skip") {
		t.Fatal("input.conf must not bind the seek keys: the skin owns them")
	}
	l, _ := os.ReadFile(lua)
	for _, k := range []string{"sail-skip", "sail-seek-flash", "sail-aspect", "sail-next", "relative+exact", "sail-picture-reset", `"1:1"`} {
		if !strings.Contains(string(l), k) {
			t.Fatalf("script lacks %q", k)
		}
	}
	// A skip seeks at once and asks the skin for the flash; presses are never added up and no mpv text is shown.
	if strings.Contains(string(l), "acc = acc") {
		t.Fatal("a skip must not be accumulated")
	}
	skipAt := strings.Index(string(l), `register_script_message("sail-skip"`)
	if skipAt < 0 || !strings.Contains(string(l)[skipAt:skipAt+400], "sail-seek-flash") {
		t.Fatal("a skip must seek at once and ask the skin for the flash")
	}
	args := mpvPlayerArgs("http://h/t/torrent-stream/x/0", "T", in, lua, skin, playerExtra{NextURL: "http://h/t/torrent-stream-next/x", SubFile: "/s/a.srt", SubURL: "http://h/t/subtitle-auto/x", SubStart: 1})
	j := strings.Join(args, "\n")
	for _, k := range []string{"--input-conf=" + in, "--script=" + lua, "sail-hasnext=yes,sail-next=http://h/t/torrent-stream-next/x,sail-hasprev=no,sail-prev=,sail-sub=http://h/t/subtitle-auto/x,sail-subk=1", "--sub-file=/s/a.srt"} {
		if !strings.Contains(j, k) {
			t.Fatalf("args lack %q: %v", k, args)
		}
	}
	if !strings.Contains(strings.Join(mpvPlayerArgs("u", "T", in, lua, skin, playerExtra{}), "\n"), "sail-hasnext=no") {
		t.Fatal("no next episode must say so")
	}
	if args[len(args)-1] != "http://h/t/torrent-stream/x/0" {
		t.Fatal("the address must come last")
	}
}

func TestStreamNextMovesToNextFile(t *testing.T) {
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Show"), 0755)
	for _, n := range []string{"Show.E1.mkv", "Show.E2.mkv", "Show.E10.mkv"} {
		os.WriteFile(filepath.Join(root, "Show", n), make([]byte, 20000), 0644)
	}
	h, err := e.AddFile(buildTorrentFrom(t, filepath.Join(root, "Show")))
	if err != nil {
		t.Fatal(err)
	}
	// file order inside a torrent is sorted by path: E1, E10, E2
	names := e.videoNames(h)
	if len(names) != 3 {
		t.Fatal(names)
	}
	e.streams = map[string]*torrentStreamState{h: {File: indexOf(names, "Show.E1.mkv")}}
	i, err := e.StreamNext(h)
	if err != nil || !strings.HasSuffix(names[i], "E2.mkv") {
		t.Fatalf("got %d %v", i, err)
	}
	if e.streams[h].File != i {
		t.Fatal("stream state not moved")
	}
	i, err = e.StreamNext(h)
	if err != nil || !strings.HasSuffix(names[i], "E10.mkv") {
		t.Fatalf("got %d %v", i, err)
	}
	if _, err = e.StreamNext(h); err == nil {
		t.Fatal("the last file has no next")
	}
}

func indexOf(names []string, suffix string) int {
	for i, n := range names {
		if strings.HasSuffix(n, suffix) {
			return i
		}
	}
	return -1
}

// The player walks videos in episode order: season first, then episode, natural name sort when nothing has
// an episode marker. Episodes are never assumed consecutive and non-video files are skipped.
func TestVideoOrderEpisodeSeasonGaps(t *testing.T) {
	names := []string{
		"Show/Show.S02E01.1080p.mkv",
		"Show/ReadMe.nfo",
		"Show/Show.S01E10.720p.avi",
		"Show/Show.S01E02.English.srt",
		"Show/Show.S01E02.mkv",
		"Show/cover.jpg",
		"Show/Show.S01E01.mkv",
		"Show/Show.S01E05 (director's cut).mp4",
		"Show/Show.S01E09.mkv",
	}
	var got []string
	for _, v := range videoOrder(names) {
		got = append(got, v.n)
	}
	want := []string{
		"Show.S01E01.mkv", "Show.S01E02.mkv", "Show.S01E05 (director's cut).mp4",
		"Show.S01E09.mkv", "Show.S01E10.720p.avi", "Show.S02E01.1080p.mkv",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("at %d: got %v want %v (all %v)", i, got[i], want[i], got)
		}
	}
	// prev/next walk the gaps: from E05 the previous video is E02 and the next is E09.
	cur := indexOf(names, "cut).mp4")
	if p := prevVideoIndex(names, cur); !strings.HasSuffix(names[p], "S01E02.mkv") {
		t.Fatalf("prev of E05: %v", names[p])
	}
	if n := nextVideoIndex(names, cur); !strings.HasSuffix(names[n], "S01E09.mkv") {
		t.Fatalf("next of E05: %v", names[n])
	}
	// The first and the last video have no neighbour.
	first := indexOf(names, "S01E01.mkv")
	last := indexOf(names, "S02E01.1080p.mkv")
	if prevVideoIndex(names, first) != -1 {
		t.Fatal("first video has no previous")
	}
	if nextVideoIndex(names, last) != -1 {
		t.Fatal("last video has no next")
	}
}

// Bare Exx, 1xNN and "Episode N" markers order too; odd names without any marker fall back to natural
// name sort after the marked files; a comma in a name breaks nothing.
func TestVideoOrderMarkerStylesAndFallback(t *testing.T) {
	names := []string{
		"zzz finale.mp4",
		"Show.1x10.HDTV.mkv",
		"Show.E03.720p.mkv",
		"Show.E01.mkv",
		"bonus, interview (uncut).mp4",
		"Show.E02.x264.mkv",
	}
	var got []string
	for _, v := range videoOrder(names) {
		got = append(got, v.n)
	}
	want := []string{
		"Show.E01.mkv", "Show.E02.x264.mkv", "Show.E03.720p.mkv", "Show.1x10.HDTV.mkv",
		"bonus, interview (uncut).mp4", "zzz finale.mp4",
	}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

// The skin reads its arrows and hover cards from sail-pn.json: names with commas survive because it is a
// file, not a script option.
func TestWriteMpvPnFile(t *testing.T) {
	dir := t.TempDir()
	x := playerExtra{
		PrevURL: "http://h/t/torrent-stream-prev/abc", NextURL: "http://h/t/torrent-stream-next/abc",
		PrevName: "Show.S01E04.mkv", NextName: "bonus, interview (uncut).mp4",
		PrevPos: 4, NextPos: 6, VidCount: 6,
	}
	if err := writeMpvPnFile(dir, x, "http://h/t/torrent-stream/abc/4"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "sail-pn.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["single"] != false || m["has_prev"] != true || m["has_next"] != true {
		t.Fatalf("flags: %v", m)
	}
	if m["next_name"] != "bonus, interview (uncut).mp4" {
		t.Fatalf("comma name damaged: %v", m["next_name"])
	}
	if m["prev_idx"].(float64) != 4 || m["next_idx"].(float64) != 6 || m["count"].(float64) != 6 {
		t.Fatalf("positions: %v", m)
	}
	if m["cur_url"] != "http://h/t/torrent-stream/abc/4" {
		t.Fatalf("cur_url: %v", m["cur_url"])
	}
	// One video: the skin hides both arrows.
	if err := writeMpvPnFile(dir, playerExtra{VidCount: 1}, ""); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(dir, "sail-pn.json"))
	_ = json.Unmarshal(b, &m)
	if m["single"] != true || m["has_prev"] != false || m["has_next"] != false {
		t.Fatalf("single: %v", m)
	}
}

// The legacy script gets matching prev/next options; the skin file must not rely on script options for names.
func TestMpvPlayerArgsPrevNext(t *testing.T) {
	args := strings.Join(mpvPlayerArgs("http://h/v", "T", "in", "sc", "sk", playerExtra{
		PrevURL: "http://h/prev", NextURL: "http://h/next",
	}), " ")
	for _, k := range []string{"sail-hasprev=yes", "sail-prev=http://h/prev", "sail-hasnext=yes", "sail-next=http://h/next"} {
		if !strings.Contains(args, k) {
			t.Fatalf("args lack %q: %s", k, args)
		}
	}
}

// The engine moves both ways through the episode order, skipping the non-video files between the videos.
func TestStreamPrevMovesToPreviousFile(t *testing.T) {
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Show"), 0755)
	for _, n := range []string{"Show.E1.mkv", "Show.E2.mkv", "Show.E10.mkv", "notes.nfo", "Show.E2.eng.srt", "poster.jpg"} {
		os.WriteFile(filepath.Join(root, "Show", n), make([]byte, 20000), 0644)
	}
	h, err := e.AddFile(buildTorrentFrom(t, filepath.Join(root, "Show")))
	if err != nil {
		t.Fatal(err)
	}
	names := e.videoNames(h)
	e.streams = map[string]*torrentStreamState{h: {File: indexOf(names, "Show.E10.mkv")}}
	i, err := e.StreamPrev(h)
	if err != nil || !strings.HasSuffix(names[i], "Show.E2.mkv") {
		t.Fatalf("prev of E10: got %d %v", i, err)
	}
	if e.streams[h].File != i {
		t.Fatal("stream state not moved")
	}
	i, err = e.StreamPrev(h)
	if err != nil || !strings.HasSuffix(names[i], "Show.E1.mkv") {
		t.Fatalf("prev of E2: got %d %v", i, err)
	}
	if _, err = e.StreamPrev(h); err == nil {
		t.Fatal("the first file has no previous")
	}
	// and back forward again
	i, err = e.StreamNext(h)
	if err != nil || !strings.HasSuffix(names[i], "Show.E2.mkv") {
		t.Fatalf("next of E1: got %d %v", i, err)
	}
}

// The panel's language names come out of file names in every common spelling.
func TestGuessSubDisplay(t *testing.T) {
	for name, want := range map[string]string{
		"Show.S01E02.eng.srt":           "English",
		"Show.S01E02.English.srt":       "English",
		"Show.S01E02.ar.srt":            "Arabic",
		"Show_S01E02 [Arabic].ass":      "Arabic",
		"Show.S01E02.farsi_persian.srt": "Farsi",
		"Show.S01E02.deu.srt":           "German",
		"Show.S01E02.srt":               "",
		"Show.S01E02.hi.srt":            "Hindi",
	} {
		if got := guessSubDisplay(name); got != want {
			t.Fatalf("%s: got %q want %q", name, got, want)
		}
	}
}

// The skin reads its subtitle panel from sail-subs.json: languages, torrent files with their torrent index,
// online results grouped by language with the download index the subtitle-auto route expects.
func TestWriteMpvSubsFile(t *testing.T) {
	dir := t.TempDir()
	files := []mpvSubFile{{Name: "Show.S01E02.eng.srt", Lang: "English", Fmt: "SRT", Idx: 3}}
	online := map[string][]mpvSubOnline{
		"English": {{Name: "Show.S01E02.WEB.srt", Note: "SubDL · Hearing impaired", Fmt: "SRT", ID: 2}},
	}
	if err := writeMpvSubsFile(dir, []string{"English", "Arabic"}, files, online); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "sail-subs.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Langs []string `json:"user_langs"`
		Files []struct {
			Name string `json:"name"`
			Lang string `json:"lang"`
			Idx  int    `json:"idx"`
		} `json:"torrent_files"`
		Online map[string][]struct {
			Name string `json:"name"`
			Note string `json:"note"`
			ID   int    `json:"id"`
		} `json:"online"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Langs) != 2 || m.Langs[1] != "Arabic" {
		t.Fatalf("langs: %v", m.Langs)
	}
	if len(m.Files) != 1 || m.Files[0].Idx != 3 || m.Files[0].Lang != "English" {
		t.Fatalf("files: %+v", m.Files)
	}
	if len(m.Online["English"]) != 1 || m.Online["English"][0].ID != 2 {
		t.Fatalf("online: %+v", m.Online)
	}
}

// The legacy script gets the torrent-subtitle base address for the panel's picks.
func TestMpvPlayerArgsSubFileBase(t *testing.T) {
	args := strings.Join(mpvPlayerArgs("http://h/v", "T", "in", "sc", "sk", playerExtra{SubBase: "http://h/t/torrent-sub-file/abc"}), " ")
	if !strings.Contains(args, "sail-subfile=http://h/t/torrent-sub-file/abc") {
		t.Fatalf("args: %s", args)
	}
}
