package main

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

func TestPauseClosesPeersAndStopsTransfer(t *testing.T) {
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, "pack"), 0o755)
	data := make([]byte, 3<<20)
	rand.Read(data)
	os.WriteFile(filepath.Join(src, "pack", "a.bin"), data, 0o644)
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(filepath.Join(src, "pack")); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	mi := metainfo.MetaInfo{InfoBytes: ib}
	mb, _ := bencode.Marshal(mi)
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = src
	cfg.Seed = true
	cfg.NoDHT = true
	cfg.DisableTrackers = true
	cfg.DisableIPv6 = true
	cfg.DefaultStorage = storage.NewFile(src)
	seeder, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	st, _ := seeder.AddTorrent(&mi)
	<-st.GotInfo()
	st.VerifyData()

	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	got, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	lt := e.find(got.Hash)
	lt.AddPeers([]torrent.PeerInfo{{Addr: seeder.ListenAddrs()[0], Trusted: true}})
	e.mu.Unlock()
	if err := e.Start(got.Hash, map[int]bool{}, ""); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(15 * time.Second); lt.Stats().ActivePeers == 0 && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
	}
	e.SetPaused(got.Hash, true)
	time.Sleep(2 * time.Second)
	a := lt.BytesCompleted()
	time.Sleep(1500 * time.Millisecond)
	if lt.BytesCompleted() != a {
		t.Fatal("a paused torrent kept downloading")
	}
	if n := lt.Stats().ActivePeers; n != 0 {
		t.Fatalf("a paused torrent kept %d peer connections", n)
	}
	l := e.List()
	if len(l) != 1 || l[0].Status != "paused" || l[0].DownSpeed != 0 || l[0].UpSpeed != 0 || l[0].Peers != 0 || l[0].Seeds != 0 {
		t.Fatalf("paused row shows activity: %+v", l)
	}
	e.SetPaused(got.Hash, false)
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		if l := e.List(); len(l) == 1 && l[0].Status == "seeding" {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("resume did not finish the download")
}

func TestFriendlyTrackerErr(t *testing.T) {
	for in, want := range map[string]string{
		`Get "http://t.example/announce?info_hash=abc&uk=1": context deadline exceeded`: "No response",
		`Get "http://t.example/announce": dial tcp: lookup t.example: no such host`:     "Address not found",
		`dial tcp 1.2.3.4:80: connect: connection refused`:                              "Connection refused",
		`Get "https://t.example/a": stopped after 10 redirects`:                         "Redirect not followed",
		`tls: failed to verify certificate: x509: certificate has expired`:              "Certificate problem",
		`something odd`: "Tracker refused the request",
	} {
		if got := friendlyTrackerErr(errors.New(in)); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}
