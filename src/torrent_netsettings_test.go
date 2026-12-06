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
	// The default is the automatic listen port: Sail's own log shows a new port at every start (55585, 57352,
	// 51005 ...), so the client must be told to ask the system for one, not to keep the library default.
	if cfg.ListenPort != 0 || cfg.EstablishedConnsPerTorrent != before.EstablishedConnsPerTorrent {
		t.Fatalf("default listen port must be automatic (0) and the connection count must not change: %d", cfg.ListenPort)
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

// The three listen-port modes: automatic asks for a new port at every start, "keep" uses the number Sail saved
// the first time, "fixed" uses the number the user typed, and an impossible number falls back to automatic
// instead of leaving torrents unable to start.
func TestTorrentListenPortModes(t *testing.T) {
	cases := []struct {
		in   TorrentSettings
		want int
	}{
		{TorrentSettings{PortMode: "auto", Port: 5000}, 0},
		{TorrentSettings{PortMode: "keep"}, 0},
		{TorrentSettings{PortMode: "keep", Port: 45678}, 45678},
		{TorrentSettings{PortMode: "fixed", Port: 50000}, 50000},
		{TorrentSettings{PortMode: "fixed", Port: 80}, 0},
		{TorrentSettings{PortMode: "fixed", Port: 0}, 0},
		{TorrentSettings{Port: 5000}, 5000},
		{TorrentSettings{RandomPort: true, Port: 5000}, 0},
		{TorrentSettings{}, 0},
	}
	for _, c := range cases {
		cfg := torrent.NewDefaultClientConfig()
		c.in.clean().applyClientConfig(cfg)
		if cfg.ListenPort != c.want {
			t.Fatalf("%+v gave listen port %d, want %d", c.in, cfg.ListenPort, c.want)
		}
	}
}

// Settings saved before this option existed keep their meaning: a port number stayed fixed, 0 or "random" kept
// asking the system for one.
func TestTorrentListenPortOldSettingsKeepMeaning(t *testing.T) {
	if got := (TorrentSettings{Port: 51413}).clean().PortMode; got != "fixed" {
		t.Fatalf("a saved port must stay fixed, got mode %q", got)
	}
	if got := (TorrentSettings{Port: 0}).clean().PortMode; got != "auto" {
		t.Fatalf("no saved port must stay automatic, got mode %q", got)
	}
	if got := (TorrentSettings{Port: 51413, RandomPort: true}).clean(); got.PortMode != "auto" || got.Port != 0 {
		t.Fatalf("a saved random port must stay automatic, got %+v", got)
	}
	if got := (TorrentSettings{PortMode: "nonsense", Port: 51413}).clean().PortMode; got != "fixed" {
		t.Fatalf("an unknown mode must fall back to the saved port, got %q", got)
	}
}

// Connectability: with no engine running there is no port, so the state is offline and never "online".
func TestTorrentConnectabilityOffline(t *testing.T) {
	e := &torrentEngine{}
	if st, port := e.connectability(); st != "offline" || port != 0 {
		t.Fatalf("no client: state %q port %d, want offline/0", st, port)
	}
	a := &App{}
	if v := a.torrentConnect(); v.State != "offline" || v.Port != 0 || !v.Local {
		t.Fatalf("view with no engine: %+v", v)
	}
}
