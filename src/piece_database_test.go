package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/storage"
)

// The real failure from his log: the piece database panics with "page 3 already freed". The database has to be reset
// and the torrent restored, not skipped, and the app must stay up.
func TestCorruptPieceDatabaseIsResetAndTheTorrentRestores(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "trigger-torrent.torrent"))
	if err != nil {
		t.Fatal(err)
	}
	stateDir, saveDir, logDir := t.TempDir(), t.TempDir(), t.TempDir()
	setAppLogDir(logDir)
	defer setAppLogDir("")
	writeSavedTorrent(t, stateDir, data, true, saveDir)
	db := pieceDatabasePath(saveDir)
	calls := 0
	old := addTorrentForRestore
	defer func() { addTorrentForRestore = old }()
	addTorrentForRestore = func(c *torrent.Client, spec *torrent.TorrentSpec) (*torrent.Torrent, error) {
		calls++
		if calls == 1 {
			// The database tears after the startup check has passed the folder, which is the state his log shows: the
			// file was fine when Sail opened it and torn by the time a piece was marked complete.
			if e := os.WriteFile(db, []byte("a piece map with a broken freelist"), 0o600); e != nil {
				t.Fatal(e)
			}
			panic("page 3 already freed")
		}
		tr, _, err := c.AddTorrentSpec(spec)
		return tr, err
	}
	e := &torrentEngine{dir: saveDir, stateDir: stateDir, local: true}
	defer e.Close()
	done := make(chan struct{})
	go func() { e.Restore(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the restore did not finish")
	}
	if calls != 2 {
		t.Fatalf("the torrent was added %d times, so the reset did not retry once", calls)
	}
	if n := len(e.List()); n != 1 {
		t.Fatalf("the torrent was not restored after the reset: %d in the list", n)
	}
	log := readAppLog(logDir)
	if !strings.Contains(log, "is corrupt") || !strings.Contains(log, "already freed") {
		t.Fatalf("the corrupt piece database was not named in the log: %s", log)
	}
	if !strings.Contains(log, "was restored after its piece database was reset") {
		t.Fatalf("the log does not say the torrent came back: %s", log)
	}
	if copies, _ := filepath.Glob(db + ".corrupt-*"); len(copies) != 1 {
		t.Fatalf("the corrupt database was not kept aside: %v", copies)
	}
}

// A healthy piece database is never touched.
func TestHealthyPieceDatabaseIsNotTouched(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "trigger-torrent.torrent"))
	if err != nil {
		t.Fatal(err)
	}
	stateDir, saveDir, logDir := t.TempDir(), t.TempDir(), t.TempDir()
	setAppLogDir(logDir)
	defer setAppLogDir("")
	writeSavedTorrent(t, stateDir, data, true, saveDir)
	// A real, healthy piece map, made by the same library Sail uses.
	pc, err := storage.NewBoltPieceCompletion(saveDir)
	if err != nil {
		t.Fatal(err)
	}
	pc.Close()
	e := &torrentEngine{dir: saveDir, stateDir: stateDir, local: true}
	e.Restore()
	n := len(e.List())
	e.Close()
	if n != 1 {
		t.Fatalf("the healthy torrent was not restored: %d in the list", n)
	}
	if log := readAppLog(logDir); strings.Contains(log, "is corrupt") {
		t.Fatalf("a healthy piece database was reset: %s", log)
	}
	db := pieceDatabasePath(saveDir)
	if copies, _ := filepath.Glob(db + ".corrupt-*"); len(copies) != 0 {
		t.Fatalf("a healthy piece database was moved aside: %v", copies)
	}
	if _, err := os.Stat(db); err != nil {
		t.Fatalf("the healthy piece database is gone: %v", err)
	}
}

// A database that is still broken after the reset is skipped with its reason, once, and never in a loop.
func TestSecondCorruptionInTheSameRunDoesNotLoop(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "trigger-torrent.torrent"))
	if err != nil {
		t.Fatal(err)
	}
	stateDir, saveDir, logDir := t.TempDir(), t.TempDir(), t.TempDir()
	setAppLogDir(logDir)
	defer setAppLogDir("")
	writeSavedTorrent(t, stateDir, data, true, saveDir)
	calls := 0
	old := addTorrentForRestore
	defer func() { addTorrentForRestore = old }()
	addTorrentForRestore = func(c *torrent.Client, spec *torrent.TorrentSpec) (*torrent.Torrent, error) {
		calls++
		panic("page 7 already freed")
	}
	e := &torrentEngine{dir: saveDir, stateDir: stateDir, local: true}
	defer e.Close()
	done := make(chan struct{})
	go func() { e.Restore(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the restore looped or hung on a database that stays broken")
	}
	if calls != 2 {
		t.Fatalf("the library add was tried %d times; it must be tried twice at most", calls)
	}
	list := e.List()
	if len(list) != 1 || list[0].Status != "error" || list[0].Broken == "" {
		t.Fatalf("a torrent whose database stays broken must stay visible as broken: %+v", list)
	}
	if log := readAppLog(logDir); !strings.Contains(log, "still failed after its piece database was reset") {
		t.Fatalf("the log does not say the torrent was skipped after the reset: %s", log)
	}
}
