package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// The requirement from his report: one bad torrent record can never take the app down or break the page. Every record
// that cannot be restored has to end up in the list, marked with its reason, so it can be seen and removed.

func appendSavedRecord(t *testing.T, stateDir string, rec savedTorrent) {
	t.Helper()
	p := filepath.Join(stateDir, "torrents.json")
	var list []savedTorrent
	if b, err := os.ReadFile(p); err == nil {
		if err := json.Unmarshal(b, &list); err != nil {
			t.Fatal(err)
		}
	}
	list = append(list, rec)
	b, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// tinyTorrentBytes is a second, valid torrent, so a test can have two records that are not the same one twice.
func tinyTorrentBytes(t *testing.T) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "tiny.bin")
	if err := os.WriteFile(p, bytes.Repeat([]byte("sail"), 4000), 0o600); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 16384}
	if err := info.BuildFromFilePath(p); err != nil {
		t.Fatal(err)
	}
	ib, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	b, err := bencode.Marshal(metainfo.MetaInfo{InfoBytes: ib})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func restoreWithin(t *testing.T, e *torrentEngine) {
	t.Helper()
	done := make(chan struct{})
	go func() { e.Restore(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the restore did not finish")
	}
}

func entryFor(list []torrentInfo, hash string) *torrentInfo {
	for i := range list {
		if list[i].Hash == hash {
			return &list[i]
		}
	}
	return nil
}

// A record whose .torrent file cannot be read is kept in the list as broken, the good record still loads, and removing
// the broken one clears it for good.
func TestABadTorrentRecordIsKeptInTheListAsBroken(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "trigger-torrent.torrent"))
	if err != nil {
		t.Fatal(err)
	}
	stateDir, saveDir, logDir := t.TempDir(), t.TempDir(), t.TempDir()
	setAppLogDir(logDir)
	defer setAppLogDir("")
	goodHash := writeSavedTorrent(t, stateDir, data, true, saveDir)
	badHash := strings.Repeat("ab", 20)
	if err := os.WriteFile(filepath.Join(stateDir, "torrents", badHash+".torrent"), []byte("this is not a torrent"), 0o600); err != nil {
		t.Fatal(err)
	}
	appendSavedRecord(t, stateDir, savedTorrent{Hash: badHash, Dir: saveDir, Paused: true})

	e := &torrentEngine{dir: saveDir, stateDir: stateDir, local: true}
	restoreWithin(t, e)
	list := e.List()
	if len(list) != 2 {
		e.Close()
		t.Fatalf("the list has %d entries; the bad record must stay visible next to the good one: %+v", len(list), list)
	}
	if entryFor(list, goodHash) == nil {
		e.Close()
		t.Fatal("the good torrent was not restored")
	}
	bad := entryFor(list, badHash)
	if bad == nil {
		e.Close()
		t.Fatal("the bad record is not in the list")
	}
	if bad.Status != "error" || bad.Broken == "" {
		e.Close()
		t.Fatalf("the bad record is not marked broken: status %q reason %q", bad.Status, bad.Broken)
	}
	if !strings.Contains(bad.Broken, "could not be read") {
		e.Close()
		t.Fatalf("the reason does not say what is wrong: %q", bad.Broken)
	}

	// Removing it clears it, its saved copy goes, and the next start does not bring it back.
	if left := e.RemoveWithReport(badHash, false, true); len(left) != 0 {
		e.Close()
		t.Fatalf("removing the broken record reported files left behind: %v", left)
	}
	if n := len(e.List()); n != 1 {
		e.Close()
		t.Fatalf("the list still has %d entries after removing the broken one", n)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "torrents", badHash+".torrent")); !os.IsNotExist(err) {
		e.Close()
		t.Fatalf("the saved copy of the broken record is still there: %v", err)
	}
	e.Close()

	again := &torrentEngine{dir: saveDir, stateDir: stateDir, local: true}
	restoreWithin(t, again)
	n := len(again.List())
	again.Close()
	if n != 1 {
		t.Fatalf("the removed record came back: %d in the list", n)
	}
	if log := readAppLog(logDir); !strings.Contains(log, "kept in the list as broken") {
		t.Fatalf("the log does not say the record was kept as broken: %s", log)
	}
}

// A torrent whose folder is not there lands as broken instead of sitting at 0% and pretending to download, and its
// record stays saved so plugging the drive back in brings it back.
func TestATorrentWhoseFolderIsGoneIsKeptAsBroken(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "trigger-torrent.torrent"))
	if err != nil {
		t.Fatal(err)
	}
	stateDir, logDir := t.TempDir(), t.TempDir()
	setAppLogDir(logDir)
	defer setAppLogDir("")
	gone := filepath.Join(t.TempDir(), "drive-that-is-not-plugged-in")
	hash := writeSavedTorrent(t, stateDir, data, true, gone)

	e := &torrentEngine{dir: t.TempDir(), stateDir: stateDir, local: true}
	restoreWithin(t, e)
	list := e.List()
	e.Close()
	if len(list) != 1 {
		t.Fatalf("the record with a missing folder is not in the list: %+v", list)
	}
	if list[0].Status != "error" || !strings.Contains(list[0].Broken, "is not there") {
		t.Fatalf("the record with a missing folder is not marked broken: status %q reason %q", list[0].Status, list[0].Broken)
	}
	b, err := os.ReadFile(filepath.Join(stateDir, "torrents.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), hash) {
		t.Fatalf("the record was dropped from the saved list: %s", b)
	}
}

// A torrent that blows up inside the library costs that torrent, not the rest of the list and not the process.
func TestOneBadTorrentDoesNotCostTheOthers(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "trigger-torrent.torrent"))
	if err != nil {
		t.Fatal(err)
	}
	tiny := tinyTorrentBytes(t)
	stateDir, saveDir, logDir := t.TempDir(), t.TempDir(), t.TempDir()
	setAppLogDir(logDir)
	defer setAppLogDir("")
	goodHash := writeSavedTorrent(t, stateDir, data, true, saveDir)
	writeSavedTorrent(t, stateDir, tiny, true, saveDir) // replaces the list with just this one
	appendSavedRecord(t, stateDir, savedTorrent{Hash: goodHash, Dir: saveDir, Paused: true})
	var tinyHash string
	if mi, err := metainfo.Load(bytes.NewReader(tiny)); err == nil {
		tinyHash = mi.HashInfoBytes().HexString()
	}

	calls := 0
	old := addTorrentForRestore
	defer func() { addTorrentForRestore = old }()
	addTorrentForRestore = func(c *torrent.Client, spec *torrent.TorrentSpec) (*torrent.Torrent, error) {
		calls++
		if calls == 1 {
			panic("slice bounds out of range [3] with length 2")
		}
		tr, _, err := c.AddTorrentSpec(spec)
		return tr, err
	}

	e := &torrentEngine{dir: saveDir, stateDir: stateDir, local: true}
	restoreWithin(t, e)
	list := e.List()
	e.Close()
	if len(list) != 2 {
		t.Fatalf("the list has %d entries; the good torrent and the broken one must both be there: %+v", len(list), list)
	}
	if entryFor(list, goodHash) == nil {
		t.Fatal("the good torrent was lost because another record panicked")
	}
	if e2 := entryFor(list, tinyHash); e2 == nil || e2.Status != "error" || e2.Broken == "" {
		t.Fatalf("the torrent that panicked is not marked broken: %+v", entryFor(list, tinyHash))
	}
	if log := readAppLog(logDir); !strings.Contains(log, "kept in the list as broken") {
		t.Fatalf("the log does not say a record was kept as broken: %s", log)
	}
}
