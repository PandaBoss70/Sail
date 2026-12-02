package main

import (
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
)

func TestTorrentNetworkSettingsDefaultsKeepOldBehaviour(t *testing.T) {
	cfg := torrent.NewDefaultClientConfig()
	before := *cfg
	TorrentSettings{}.clean().applyClientConfig(cfg)
	if cfg.NoDefaultPortForwarding || cfg.NoDHT || cfg.DisablePEX || cfg.DisableUTP || cfg.DisableTCP || cfg.AnonymousMode {
		t.Fatal("defaults must leave every network feature on and anonymous mode off")
	}
	if cfg.LocalServiceDiscovery != nil {
		t.Fatal("local discovery stays off by default")
	}
	if cfg.ListenPort != before.ListenPort || cfg.EstablishedConnsPerTorrent != before.EstablishedConnsPerTorrent {
		t.Fatal("default port and connection count must not change")
	}
	if cfg.HeaderObfuscationPolicy != before.HeaderObfuscationPolicy || cfg.CryptoProvides != before.CryptoProvides {
		t.Fatal("default encryption must not change")
	}
}

func TestTorrentNetworkSettingsApply(t *testing.T) {
	cfg := torrent.NewDefaultClientConfig()
	s := TorrentSettings{Port: 5000, RandomPort: true, NoPortForward: true, NoDHT: true, NoPEX: true, LSD: true, NoUTP: true, NoTCP: true,
		Encryption: "require", Anonymous: true, MaxConns: 30, RatioLimit: -1, SeedMinutes: -5}.clean()
	if s.NoTCP || s.RatioLimit != 0 || s.SeedMinutes != 0 {
		t.Fatalf("clean must refuse both transports off and negative limits: %+v", s)
	}
	s.applyClientConfig(cfg)
	if cfg.ListenPort != 0 || !cfg.NoDefaultPortForwarding || !cfg.NoDHT || !cfg.DisablePEX || !cfg.DisableUTP || !cfg.AnonymousMode || cfg.LocalServiceDiscovery == nil || cfg.EstablishedConnsPerTorrent != 30 {
		t.Fatalf("options not applied: %+v", cfg.ListenPort)
	}
	if !cfg.HeaderObfuscationPolicy.RequirePreferred {
		t.Fatal("require encryption not applied")
	}
	s2 := TorrentSettings{Port: 5000, Encryption: "off"}.clean()
	cfg2 := torrent.NewDefaultClientConfig()
	s2.applyClientConfig(cfg2)
	if cfg2.ListenPort != 5000 || cfg2.HeaderObfuscationPolicy.Preferred {
		t.Fatal("fixed port or encryption off not applied")
	}
}

func TestSeedingStopsAtTimeLimit(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "pack")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "a.bin"), make([]byte, 100<<10), 0o644)
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(dir); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	mb, _ := bencode.Marshal(metainfo.MetaInfo{InfoBytes: ib})
	e := &torrentEngine{dir: root, local: true, set: TorrentSettings{SeedMinutes: 1}}
	defer e.Close()
	inf, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(inf.Hash, nil, ""); err != nil {
		t.Fatal(err)
	}
	var l []torrentInfo
	for i := 0; i < 100; i++ {
		l = e.List()
		if len(l) == 1 && l[0].Status == "seeding" {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if len(l) != 1 || l[0].Status != "seeding" || l[0].NoUpload {
		t.Fatalf("expected a seeding torrent with upload on: %+v", l)
	}
	e.mu.Lock()
	e.seedSince[inf.Hash] = time.Now().Add(-2 * time.Minute)
	e.mu.Unlock()
	if l = e.List(); !l[0].NoUpload {
		t.Fatal("upload should be off after the time limit")
	}
	e.SetSeeding(inf.Hash, true)
	if l = e.List(); l[0].NoUpload {
		t.Fatal("the user can turn upload back on and the limit does not stop it again")
	}
}
