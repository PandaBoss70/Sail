package main

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"golang.org/x/time/rate"
)

func TestTorrentSettingsClean(t *testing.T) {
	c := TorrentSettings{DownKB: -5, UpKB: 99999999999, Port: 70000, MaxActive: 500, CacheGB: -1, WatchDir: "  /x "}.clean()
	if c.DownKB != 0 || c.UpKB != 10_000_000 || c.Port != 65535 || c.MaxActive != 100 || c.CacheGB != 0 || c.WatchDir != "/x" {
		t.Fatalf("%+v", c)
	}
	if (TorrentSettings{}).cacheGB() != 5 || (TorrentSettings{CacheGB: 8}).cacheGB() != 8 {
		t.Fatal("cache default")
	}
}

func TestGlobalLimitApplies(t *testing.T) {
	e := &torrentEngine{dir: t.TempDir(), local: true}
	e.ApplySettings(TorrentSettings{DownKB: 100, UpKB: 50})
	if e.dlim.Limit() != rate.Limit(100*1024) || e.ulim.Limit() != rate.Limit(50*1024) {
		t.Fatal("limits not set")
	}
	e.ApplySettings(TorrentSettings{})
	if e.dlim.Limit() != rate.Inf {
		t.Fatal("limit not cleared")
	}
}

func mkTestTorrent(t *testing.T, name string) []byte {
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, name), 0o755)
	data := make([]byte, 200<<10)
	rand.Read(data)
	os.WriteFile(filepath.Join(src, name, "a.bin"), data, 0o644)
	info := metainfo.Info{PieceLength: 64 << 10}
	if err := info.BuildFromFilePath(filepath.Join(src, name)); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	b, _ := bencode.Marshal(metainfo.MetaInfo{InfoBytes: ib})
	return b
}

func TestQueueLimitsActiveDownloads(t *testing.T) {
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	var hs []string
	for _, n := range []string{"one", "two", "three"} {
		inf, err := e.Inspect("", mkTestTorrent(t, n))
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Start(inf.Hash, nil, ""); err != nil {
			t.Fatal(err)
		}
		hs = append(hs, inf.Hash)
	}
	e.ApplySettings(TorrentSettings{MaxActive: 1})
	count := func() (q int) {
		for _, x := range e.List() {
			if x.Status == "queued" {
				q++
			}
		}
		return
	}
	if count() != 2 {
		t.Fatalf("want 2 queued, got %d", count())
	}
	e.ForceStart(hs[2])
	if count() != 1 {
		t.Fatalf("force start should leave 1 queued, got %d", count())
	}
	// A queued torrent keeps its file choices, and stopping it frees it from the queue.
	e.SetPaused(hs[1], true)
	for _, x := range e.List() {
		if x.Hash == hs[1] && x.Status != "paused" {
			t.Fatalf("status %s", x.Status)
		}
	}
	e.ApplySettings(TorrentSettings{})
	if count() != 0 {
		t.Fatal("queue not cleared")
	}
}
