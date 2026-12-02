package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// makeTestTorrent writes content under root/<name>/ and returns the .torrent bytes.
func buildTorrentFrom(t *testing.T, dir string) []byte {
	t.Helper()
	info := metainfo.Info{PieceLength: 16384}
	if err := info.BuildFromFilePath(dir); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	b, err := bencode.Marshal(metainfo.MetaInfo{InfoBytes: ib})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func makeTestTorrent(t *testing.T, root string) []byte {
	t.Helper()
	src := filepath.Join(root, "Show", "Season 1")
	os.MkdirAll(src, 0755)
	os.WriteFile(filepath.Join(src, "a.bin"), make([]byte, 40000), 0644)
	info := metainfo.Info{PieceLength: 16384}
	if err := info.BuildFromFilePath(filepath.Join(root, "Show")); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	mi := metainfo.MetaInfo{InfoBytes: ib}
	b, err := bencode.Marshal(mi)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRemoveWithKeepsFilesByDefault(t *testing.T) {
	save := t.TempDir()
	data := makeTestTorrent(t, t.TempDir())
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	h, err := e.AddFile(data)
	if err != nil {
		t.Fatal(err)
	}
	e.dirs = map[string]string{h: save}
	f := filepath.Join(save, "Show", "Season 1", "a.bin")
	os.MkdirAll(filepath.Dir(f), 0755)
	os.WriteFile(f, []byte("x"), 0644)
	tf := filepath.Join(t.TempDir(), "x.torrent")
	os.WriteFile(tf, data, 0644)
	e.SetTorrentFile(h, tf)
	e.RemoveWith(h, false, false)
	if _, err := os.Stat(f); err != nil {
		t.Fatal("list-only removal deleted the data")
	}
	if _, err := os.Stat(tf); err != nil {
		t.Fatal("list-only removal deleted the .torrent")
	}
}

func TestRemoveWithDeletesDataInCustomFolderAndEmptyDirs(t *testing.T) {
	save := t.TempDir()
	data := makeTestTorrent(t, t.TempDir())
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	h, err := e.AddFile(data)
	if err != nil {
		t.Fatal(err)
	}
	e.dirs = map[string]string{h: save}
	f := filepath.Join(save, "Show", "Season 1", "a.bin")
	os.MkdirAll(filepath.Dir(f), 0755)
	os.WriteFile(f, []byte("x"), 0644)
	other := filepath.Join(save, "keep.txt")
	os.WriteFile(other, []byte("y"), 0644)
	e.RemoveWith(h, true, false)
	if _, err := os.Stat(f); err == nil {
		t.Fatal("data was not deleted")
	}
	if _, err := os.Stat(filepath.Join(save, "Show")); err == nil {
		t.Fatal("empty folders were left")
	}
	if _, err := os.Stat(other); err != nil || save == "" {
		t.Fatal("unrelated file or the save folder itself was touched")
	}
}

func TestRemoveWithDeletesSavedTorrentOnlyWhenAsked(t *testing.T) {
	data := makeTestTorrent(t, t.TempDir())
	dir := t.TempDir()
	tf := filepath.Join(dir, "x.torrent")
	os.WriteFile(tf, data, 0644)
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	h, _ := e.AddFile(data)
	e.SetTorrentFile(h, tf)
	if !e.list(false)[0].HasTorrentFile {
		t.Fatal("saved .torrent not reported")
	}
	e.RemoveWith(h, false, true)
	if _, err := os.Stat(tf); err == nil {
		t.Fatal(".torrent file was not deleted")
	}
}

func TestRemoveWithRefusesNonTorrentPaths(t *testing.T) {
	data := makeTestTorrent(t, t.TempDir())
	dir := t.TempDir()
	notes := filepath.Join(dir, "notes.txt")
	os.WriteFile(notes, []byte("keep"), 0644)
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	h, _ := e.AddFile(data)
	e.SetTorrentFile(h, notes)
	e.RemoveWith(h, false, true)
	if _, err := os.Stat(notes); err != nil {
		t.Fatal("a file that is not a .torrent was deleted")
	}
}
