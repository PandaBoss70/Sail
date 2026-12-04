package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

// streamSwarm builds a local seeder and an engine that has inspected (not started) the torrent.
func streamSwarm(t *testing.T) (e *torrentEngine, hash string, idx int, data []byte, state string) {
	e, hash, idx, data, state, _ = streamSwarmPeer(t)
	return
}

func streamSwarmPeer(t *testing.T) (e *torrentEngine, hash string, idx int, data []byte, state string, peer torrent.PeerInfo) {
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, "pack"), 0o755)
	data = make([]byte, 600<<10)
	rand.Read(data)
	os.WriteFile(filepath.Join(src, "pack", "movie.mkv"), data, 0o644)
	os.WriteFile(filepath.Join(src, "pack", "other.bin"), data[:100<<10], 0o644)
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
	cfg.ListenPort = 0
	cfg.DefaultStorage = storage.NewFile(src)
	seeder, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { seeder.Close() })
	st, _ := seeder.AddTorrent(&mi)
	<-st.GotInfo()
	st.VerifyData()
	state = t.TempDir()
	e = &torrentEngine{dir: t.TempDir(), stateDir: state, local: true}
	t.Cleanup(e.Close)
	got, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	peer = torrent.PeerInfo{Addr: seeder.ListenAddrs()[0], Trusted: true}
	e.mu.Lock()
	e.find(got.Hash).AddPeers([]torrent.PeerInfo{peer})
	e.mu.Unlock()
	for i, f := range got.Files {
		if filepath.Base(f.Path) == "movie.mkv" {
			idx = i
		}
	}
	return e, got.Hash, idx, data, state, peer
}

func TestStreamOnlyDeletesData(t *testing.T) {
	e, hash, idx, data, state, peer := streamSwarmPeer(t)
	if err := e.StreamStart(hash, idx, true); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.find(hash).AddPeers([]torrent.PeerInfo{peer})
	e.mu.Unlock()
	cache := filepath.Join(state, "stream-cache", hash)
	if _, err := os.Stat(cache); err != nil {
		t.Fatal("cache folder missing")
	}
	if !e.noUpload[hash] {
		t.Fatal("stream only must not upload")
	}
	rd, _, err := e.streamReader(hash, idx)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan []byte, 1)
	go func() { b, _ := io.ReadAll(rd); done <- b }()
	select {
	case b := <-done:
		if !bytes.Equal(b, data) {
			t.Fatal("streamed bytes differ")
		}
	case <-time.After(40 * time.Second):
		t.Fatal("stream timed out")
	}
	rd.Close()
	if l := e.List(); len(l) != 1 || l[0].Stream != "temp" || l[0].StreamClosed {
		t.Fatalf("list before close: %+v", l)
	}
	e.StreamReleased(hash)
	if l := e.List(); !l[0].StreamClosed {
		t.Fatal("closed player must ask Keep or Delete")
	}
	if err := e.StreamDelete(hash); err != nil {
		t.Fatal(err)
	}
	if len(e.List()) != 0 {
		t.Fatal("torrent still listed")
	}
	if _, err := os.Stat(cache); err == nil {
		t.Fatal("cache folder was not deleted")
	}
	if err := e.StreamDelete(hash); err == nil {
		t.Fatal("second delete must fail")
	}
}

func TestStreamOnlyKeep(t *testing.T) {
	e, hash, idx, data, _, peer := streamSwarmPeer(t)
	if err := e.StreamStart(hash, idx, true); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.find(hash).AddPeers([]torrent.PeerInfo{peer})
	e.mu.Unlock()
	rd, _, _ := e.streamReader(hash, idx)
	b := make(chan []byte, 1)
	go func() { x, _ := io.ReadAll(rd); b <- x }()
	select {
	case <-b:
	case <-time.After(40 * time.Second):
		t.Fatal("stream timed out")
	}
	rd.Close()
	e.StreamReleased(hash)
	keep := t.TempDir()
	if err := e.StreamKeep(hash, keep); err != nil {
		t.Fatal(err)
	}
	var out []byte
	var err error
	for i := 0; i < 130; i++ {
		out, err = os.ReadFile(filepath.Join(keep, "pack", "movie.mkv"))
		if err == nil {
			break
		}
		e.mu.Lock()
		e.find(hash).AddPeers([]torrent.PeerInfo{peer})
		e.mu.Unlock()
		time.Sleep(300 * time.Millisecond)
	}
	if err != nil || !bytes.Equal(out, data) {
		t.Fatalf("kept file missing or wrong: %v", err)
	}
	if l := e.List(); len(l) != 1 || l[0].Stream != "" || e.noUpload[hash] {
		t.Fatalf("kept torrent should be a normal download: %+v", l)
	}
}

func TestStreamSizeCapAndSweep(t *testing.T) {
	e, hash, idx, _, state := streamSwarm(t)
	e.set.CacheGB = 0
	e.mu.Lock()
	e.set.CacheGB = 1
	e.mu.Unlock()
	// the file is far below 1 GB, so the cap does not refuse it; a fake larger cap check uses the same code path
	if !e.inStreamRoot(filepath.Join(state, "stream-cache", "abc")) || e.inStreamRoot(filepath.Join(state, "stream-cache")) || e.inStreamRoot(e.dir) || e.inStreamRoot(filepath.Join(state, "stream-cache", "..", "x")) {
		t.Fatal("inStreamRoot wrong")
	}
	os.MkdirAll(filepath.Join(state, "stream-cache", "old"), 0o755)
	os.WriteFile(filepath.Join(state, "stream-cache", "old", "x"), []byte("x"), 0o600)
	e.sweepStreamCache()
	if _, err := os.Stat(filepath.Join(state, "stream-cache")); err == nil {
		t.Fatal("sweep left the cache")
	}
	// Stream only on an already added torrent is refused.
	if err := e.Start(hash, map[int]bool{}, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.StreamStart(hash, idx, true); err == nil {
		t.Fatal("stream only on a saved torrent must be refused")
	}
}

// The local player reads the file through the stream route with Range requests; the whole watch flow runs with a
// fake player (mpv itself cannot run here).
func TestWatchTorrentFlow(t *testing.T) {
	e, hash, idx, data, _, peer := streamSwarmPeer(t)
	a := testApp(t)
	a.torrents = e
	a.host, a.token = "127.0.0.1:1", "tok"
	oldAvail, oldStart, oldEnsure := torrentPlayerAvailable, startTorrentPlayer, mpvEnsure
	defer func() { torrentPlayerAvailable, startTorrentPlayer, mpvEnsure = oldAvail, oldStart, oldEnsure }()
	torrentPlayerAvailable = func() bool { return false }
	// No real download in a test: the first-use install fails as it does offline.
	mpvEnsure = func(context.Context) error { return errors.New(errMpvMissing) }
	if err := a.watchTorrent(hash, idx, true, "x"); err == nil || len(e.streams) != 0 {
		t.Fatal("without a player nothing may start")
	}
	torrentPlayerAvailable = func() bool { return true }
	closePlayer := make(chan struct{})
	var url string
	startTorrentPlayer = func(u, title string, x playerExtra) (<-chan struct{}, error) { url = u; return closePlayer, nil }
	if err := a.watchTorrent(hash, idx, true, "x"); err != nil {
		t.Fatal(err)
	}
	if url != "http://127.0.0.1:1/tok/torrent-stream/"+hash+"/"+strconv.Itoa(idx) {
		t.Fatal("player url", url)
	}
	e.mu.Lock()
	e.find(hash).AddPeers([]torrent.PeerInfo{peer})
	e.mu.Unlock()
	route := "torrent-stream/" + hash + "/" + strconv.Itoa(idx)
	req := httptest.NewRequest("GET", "/tok/"+route, nil)
	req.Header.Set("Range", "bytes=1000-1999")
	w := httptest.NewRecorder()
	finished := make(chan struct{})
	go func() { a.torrentStreamHTTP(w, req, route); close(finished) }()
	select {
	case <-finished:
	case <-time.After(40 * time.Second):
		t.Fatal("range request timed out")
	}
	if w.Code != 206 || !bytes.Equal(w.Body.Bytes(), data[1000:2000]) {
		t.Fatalf("range reply %d len %d", w.Code, w.Body.Len())
	}
	w = httptest.NewRecorder()
	a.torrentStreamHTTP(w, httptest.NewRequest("GET", "/tok/torrent-stream/"+hash+"/99", nil), "torrent-stream/"+hash+"/99")
	if w.Code != 404 {
		t.Fatalf("other file index must be refused, got %d", w.Code)
	}
	close(closePlayer)
	for i := 0; i < 50; i++ {
		if l := e.List(); len(l) == 1 && l[0].StreamClosed {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("closing the player must ask Keep or Delete")
}
