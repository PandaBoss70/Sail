package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// Pausing sets every file to "none" inside the engine to stop the transfer. The list must still show only the files
// the user really skipped as Skip, and no file may become Skip just because the torrent is paused.
func TestPausedTorrentKeepsFilePriorityDisplay(t *testing.T) {
	src := t.TempDir()
	dir := filepath.Join(src, "pack")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "a.bin"), make([]byte, 100<<10), 0o644)
	os.WriteFile(filepath.Join(dir, "b.bin"), make([]byte, 100<<10), 0o644)
	os.WriteFile(filepath.Join(dir, "c.bin"), make([]byte, 100<<10), 0o644)
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(dir); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	mb, _ := bencode.Marshal(metainfo.MetaInfo{InfoBytes: ib})
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	inf, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(inf.Hash, map[int]bool{2: true}, ""); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		l := e.List()
		if len(l) != 1 || len(l[0].Files) != 3 {
			t.Fatalf("%s: %+v", when, l)
		}
		for i, want := range []string{"normal", "normal", "skip"} {
			if got := l[0].Files[i].Priority; got != want {
				t.Fatalf("%s: file %d shows %q, want %q", when, i, got, want)
			}
		}
	}
	check("running")
	e.SetPaused(inf.Hash, true)
	check("paused")
	e.SetPaused(inf.Hash, false)
	check("resumed")
}
