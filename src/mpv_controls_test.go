package main

import (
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
	in, lua, err := writeMpvControls(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(in)
	for _, k := range []string{"RIGHT script-message sail-skip 10", "SHIFT+LEFT script-message sail-skip -15", "a script-message sail-aspect next", "n script-message sail-next", "SPACE cycle pause", "f cycle fullscreen", "4 add brightness 4", "b script-message sail-picture-reset"} {
		if !strings.Contains(string(b), k) {
			t.Fatalf("input.conf lacks %q", k)
		}
	}
	l, _ := os.ReadFile(lua)
	for _, k := range []string{"sail-skip", "sail-aspect", "sail-next", "acc = acc + tonumber(sec)", "relative+exact", "sail-picture-reset", `"1:1"`} {
		if !strings.Contains(string(l), k) {
			t.Fatalf("script lacks %q", k)
		}
	}
	args := mpvPlayerArgs("http://h/t/torrent-stream/x/0", "T", in, lua, playerExtra{NextURL: "http://h/t/torrent-stream-next/x", SubFile: "/s/a.srt", SubURL: "http://h/t/subtitle-auto/x", SubStart: 1})
	j := strings.Join(args, "\n")
	for _, k := range []string{"--input-conf=" + in, "--script=" + lua, "sail-hasnext=yes,sail-next=http://h/t/torrent-stream-next/x,sail-sub=http://h/t/subtitle-auto/x,sail-subk=1", "--sub-file=/s/a.srt"} {
		if !strings.Contains(j, k) {
			t.Fatalf("args lack %q: %v", k, args)
		}
	}
	if !strings.Contains(strings.Join(mpvPlayerArgs("u", "T", in, lua, playerExtra{}), "\n"), "sail-hasnext=no") {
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
