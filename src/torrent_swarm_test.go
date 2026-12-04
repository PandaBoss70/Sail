package main

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

// A local seeder and the Sail engine exchange a file over loopback: add from .torrent, skip one file, download the rest.
func TestEngineLocalSwarm(t *testing.T) {
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, "pack"), 0o755)
	data := make([]byte, 600<<10)
	rand.Read(data)
	os.WriteFile(filepath.Join(src, "pack", "a.bin"), data, 0o644)
	os.WriteFile(filepath.Join(src, "pack", "skip.bin"), data[:100<<10], 0o644)
	info := metainfo.Info{PieceLength: 64 << 10}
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
	st, err := seeder.AddTorrent(&mi)
	if err != nil {
		t.Fatal(err)
	}
	<-st.GotInfo()
	st.VerifyData()

	dst := t.TempDir()
	e := &torrentEngine{dir: dst, local: true}
	defer e.Close()
	got, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 2 {
		t.Fatalf("files %d", len(got.Files))
	}
	e.mu.Lock()
	lt := e.find(got.Hash)
	lt.AddPeers([]torrent.PeerInfo{{Addr: seeder.ListenAddrs()[0], Trusted: true}})
	e.mu.Unlock()
	skip := map[int]bool{}
	for i, f := range got.Files {
		skip[i] = filepath.Base(f.Path) == "skip.bin"
	}
	if err := e.Start(got.Hash, skip, ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		l := e.List()
		if len(l) == 1 && l[0].Status == "seeding" {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	l := e.List()
	if len(l) != 1 || l[0].Status != "seeding" {
		t.Fatalf("not finished: %+v", l)
	}
	out, err := os.ReadFile(filepath.Join(dst, "pack", "a.bin"))
	if err != nil || len(out) != len(data) {
		t.Fatalf("a.bin missing or short: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "pack", "skip.bin")); err == nil {
		if b, _ := os.ReadFile(filepath.Join(dst, "pack", "skip.bin")); len(b) > 0 && string(b) == string(data[:100<<10]) {
			t.Fatal("skipped file was downloaded")
		}
	}

	// Recheck: damage a few bytes in two pieces of the finished file; only those pieces may be fetched again.
	e.mu.Lock()
	s0 := lt.Stats()
	before := s0.BytesReadUsefulData.Int64()
	e.mu.Unlock()
	p := filepath.Join(dst, "pack", "a.bin")
	os.Chmod(p, 0o644)
	f, err := os.OpenFile(p, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteAt([]byte{1, 2, 3, 4}, 10)        // piece 0
	f.WriteAt([]byte{9, 9, 9}, 3*(64<<10)+5) // piece 3
	f.Close()
	if err := e.Recheck(got.Hash); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	deadline = time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		l := e.List()
		if len(l) == 1 && l[0].Status == "seeding" {
			b, _ := os.ReadFile(p)
			if string(b) == string(data) {
				break
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	b, _ := os.ReadFile(p)
	if string(b) != string(data) {
		t.Fatal("damaged file was not repaired")
	}
	e.mu.Lock()
	s1 := lt.Stats()
	fetched := s1.BytesReadUsefulData.Int64() - before
	e.mu.Unlock()
	t.Logf("recheck re-fetched %d bytes of %d", fetched, len(data))
	if fetched < 2*(64<<10) || fetched > 2*(64<<10)+(16<<10) {
		t.Fatalf("expected about 2 pieces (131072 bytes) re-fetched, got %d", fetched)
	}

	// Set location: move the finished torrent to another folder; files move, torrent stays complete.
	nd := t.TempDir()
	if err := e.Relocate(got.Hash, nd, true); err != nil {
		t.Fatal(err)
	}
	moved, err := os.ReadFile(filepath.Join(nd, "pack", "a.bin"))
	if err != nil || string(moved) != string(data) {
		t.Fatalf("moved file missing or different: %v", err)
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatal("old file still there")
	}
	e.mu.Lock()
	e.find(got.Hash).AddPeers([]torrent.PeerInfo{{Addr: seeder.ListenAddrs()[0], Trusted: true}})
	e.mu.Unlock()
	ok := false
	for k := 0; k < 100 && !ok; k++ {
		l := e.List()
		ok = len(l) == 1 && l[0].Status == "seeding" && l[0].Dir == nd
		time.Sleep(100 * time.Millisecond)
	}
	if !ok {
		t.Fatalf("not complete after move: %+v", e.List())
	}
	if err := e.SetLimits(got.Hash, 500, 50); err != nil {
		t.Fatal(err)
	}
	e.SetSequential(got.Hash, true)
	e.SetCategory(got.Hash, "Movies")
	l = e.List()
	if l[0].DownLimit != 500 || l[0].UpLimit != 50 || !l[0].Sequential || l[0].Category != "Movies" {
		t.Fatalf("settings not kept: %+v", l[0])
	}
	if err := e.Relocate(got.Hash, "", false); err != nil { // reannounce
		t.Fatal(err)
	}
}

// Saved torrents come back after a restart with their skipped file and paused state.
func TestEngineRestore(t *testing.T) {
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "a.bin"), make([]byte, 80<<10), 0o644)
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(src); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	mb, _ := bencode.Marshal(metainfo.MetaInfo{InfoBytes: ib})
	state, dst := t.TempDir(), t.TempDir()
	e := &torrentEngine{dir: dst, stateDir: state, local: true}
	got, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.List()) != 0 {
		t.Fatal("unconfirmed torrent must not be listed")
	}
	other := t.TempDir()
	if err := e.Start(got.Hash, map[int]bool{}, other); err != nil {
		t.Fatal(err)
	}
	e.SetPaused(got.Hash, true)
	e.Close()
	e2 := &torrentEngine{dir: dst, stateDir: state, local: true}
	defer e2.Close()
	e2.Restore()
	l := e2.List()
	if len(l) != 1 || l[0].Hash != got.Hash || l[0].Status != "paused" || l[0].Dir != other {
		t.Fatalf("restore failed: %+v", l)
	}
	e2.Remove(got.Hash)
	e3 := &torrentEngine{dir: dst, stateDir: state, local: true}
	e3.Restore()
	if len(e3.List()) != 0 {
		t.Fatal("removed torrent came back")
	}
}

// Sequential mode asks for the first missing pieces first.
func TestSeqPrioritize(t *testing.T) {
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "a.bin"), make([]byte, 640<<10), 0o644)
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(src); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	mb, _ := bencode.Marshal(metainfo.MetaInfo{InfoBytes: ib})
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	got, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	e.Start(got.Hash, map[int]bool{}, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	tt := e.find(got.Hash)
	seqPrioritize(tt, 4)
	for i := 0; i < 4; i++ {
		if tt.PieceState(i).Priority != torrent.PiecePriorityHigh {
			t.Fatalf("piece %d priority %v", i, tt.PieceState(i).Priority)
		}
	}
	if tt.PieceState(10).Priority == torrent.PiecePriorityHigh {
		t.Fatal("later piece raised too")
	}
}
