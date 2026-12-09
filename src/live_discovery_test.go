package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestLivePeerDiscovery runs the real announce and DHT paths against the network: the same calls the inspect
// wait makes. It is skipped unless SAIL_LIVE_DISCOVERY=1, so the ordinary suite stays offline.
func TestLivePeerDiscovery(t *testing.T) {
	if os.Getenv("SAIL_LIVE_DISCOVERY") == "" {
		t.Skip("set SAIL_LIVE_DISCOVERY=1 to run the live peer-discovery check")
	}
	torrentFile := os.Getenv("SAIL_LIVE_TORRENT")
	if torrentFile == "" {
		t.Fatal("set SAIL_LIVE_TORRENT to a .torrent file path")
	}
	logDir := t.TempDir()
	setAppLogDir(logDir)
	defer setAppLogDir("")
	e := &torrentEngine{dir: t.TempDir()}
	defer func() {
		e.mu.Lock()
		if e.client != nil {
			e.client.Close()
		}
		e.mu.Unlock()
	}()
	data, err := os.ReadFile(torrentFile)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := e.AddFile(data)
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	tt := e.find(hash)
	e.mu.Unlock()
	if tt == nil {
		t.Fatal("torrent not found")
	}
	out := &announceOutcome{}
	e.logTrackers(hash, tt, out)
	answered, failed, seeds := out.snapshot()
	t.Logf("trackers: answered %d failed %d seeds %d", answered, failed, seeds)
	time.Sleep(8 * time.Second)
	t.Logf("dht: %s", e.dhtStatus())
	if s, l, _, took, err := announceOnce("udp://127.0.0.1:1/announce", tt.InfoHash(), 0, 6881, announcePeerID()); err != nil {
		t.Logf("dead tracker: no answer in %d ms: %v", took.Milliseconds(), err)
	} else {
		t.Logf("dead tracker: seeds %d leechers %d in %d ms", s, l, took.Milliseconds())
	}
	logData, _ := os.ReadFile(filepath.Join(logDir, appLogName))
	t.Logf("sail.log:\n%s", logData)
}

// TestLiveInspectMagnet runs the whole inspect path the Add window uses, with a real magnet, and prints the
// log it wrote. Skipped unless SAIL_LIVE_DISCOVERY=1.
func TestLiveInspectMagnet(t *testing.T) {
	if os.Getenv("SAIL_LIVE_DISCOVERY") == "" {
		t.Skip("set SAIL_LIVE_DISCOVERY=1 to run the live inspect check")
	}
	magnet := os.Getenv("SAIL_LIVE_MAGNET")
	if magnet == "" {
		t.Fatal("set SAIL_LIVE_MAGNET")
	}
	logDir := t.TempDir()
	setAppLogDir(logDir)
	defer setAppLogDir("")
	e := &torrentEngine{dir: t.TempDir()}
	defer func() {
		e.mu.Lock()
		if e.client != nil {
			e.client.Close()
		}
		e.mu.Unlock()
	}()
	info, err := e.Inspect(magnet, nil)
	if err != nil {
		t.Logf("inspect error: %v", err)
	} else {
		t.Logf("inspect ok: %q files %d", info.Name, len(info.Files))
	}
	logData, _ := os.ReadFile(filepath.Join(logDir, appLogName))
	t.Logf("sail.log:\n%s", logData)
}
