package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/anacrolix/generics"

	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

// panicCompletion is a piece database that panics the way bbolt does when its file is torn: "page 3 already freed".
type panicCompletion struct{ closed bool }

func (p *panicCompletion) Get(metainfo.PieceKey) (storage.Completion, error) { panic("page 3 already freed") }
func (p *panicCompletion) Set(metainfo.PieceKey, gen.Option[bool]) error     { panic("page 3 already freed") }
func (p *panicCompletion) Close() error                                     { return nil }

func (p *panicCompletion) SetBatch([]storage.PieceCompletionChange) error { panic("page 3 already freed") }

func (p *panicCompletion) Checkpoint([]metainfo.PieceKey) error { panic("page 3 already freed") }

// The crash from his log: the torrent library marks a piece complete inside its own goroutine, the piece database
// panics, and the process dies with nothing in the log. Every call into the database now goes through the guard, so the
// panic is caught where it happens, the folder is reported once, and the calls answer "not complete" instead.
func TestPieceDatabasePanicDoesNotStopTheProcess(t *testing.T) {
	dir := t.TempDir()
	reports := 0
	var reason string
	gd := &pieceDBGuard{dir: dir, inner: &panicCompletion{}, onPanic: func(d, r string) {
		reports++
		reason = d + "|" + r
	}}
	// None of these may panic.
	if c, err := gd.Get(metainfo.PieceKey{}); err != nil || c.Complete {
		t.Fatalf("a panicking database answered complete=%v err=%v; it must answer not complete and no error", c.Complete, err)
	}
	if err := gd.Set(metainfo.PieceKey{}, gen.Some(true)); err != nil {
		t.Fatalf("Set after a panic returned %v; hashing must carry on", err)
	}
	if err := gd.SetBatch([]storage.PieceCompletionChange{{Key: metainfo.PieceKey{}, Complete: true}}); err != nil {
		t.Fatalf("SetBatch after a panic returned %v", err)
	}
	if err := gd.Checkpoint([]metainfo.PieceKey{{}}); err != nil {
		t.Fatalf("Checkpoint after a panic returned %v", err)
	}
	if err := gd.DeleteTorrent(metainfo.Hash{}); err != nil {
		t.Fatalf("DeleteTorrent after a panic returned %v", err)
	}
	if err := gd.Close(); err != nil {
		t.Fatalf("Close after a panic returned %v", err)
	}
	if !gd.poisoned.Load() {
		t.Fatal("the folder was not marked corrupt after the database panicked")
	}
	if reports != 1 {
		t.Fatalf("the folder was reported %d times, want exactly 1", reports)
	}
	if !strings.Contains(reason, dir) || !strings.Contains(reason, "already freed") {
		t.Fatalf("the report does not name the folder and the reason: %s", reason)
	}
	// Once the folder is corrupt the database is not touched again this run.
	if c, err := gd.Get(metainfo.PieceKey{}); err != nil || c.Complete {
		t.Fatalf("a poisoned folder still answered complete=%v err=%v", c.Complete, err)
	}
}

// A torn database has to be found and moved aside before anything opens it, because a database that is only discovered
// by writing to it is what kills the process.
func TestCorruptPieceDatabaseIsMovedAsideBeforeAnythingOpensIt(t *testing.T) {
	dir := t.TempDir()
	p := pieceDatabasePath(dir)
	if err := os.WriteFile(p, []byte("a piece map with a broken freelist"), 0o600); err != nil {
		t.Fatal(err)
	}
	validatePieceDatabase(dir)
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("the corrupt database is still in place: %v", err)
	}
	copies, _ := filepath.Glob(p + ".corrupt-*")
	if len(copies) != 1 {
		t.Fatalf("the corrupt database was not kept aside: %v", copies)
	}
	// And the folder can be opened again afterwards.
	pc, err := storage.NewBoltPieceCompletion(dir)
	if err != nil {
		t.Fatalf("the folder has no usable database after the reset: %v", err)
	}
	pc.Close()
}

// A database that is fine is left exactly where it is.
func TestHealthyPieceDatabaseIsLeftAloneByTheCheck(t *testing.T) {
	dir := t.TempDir()
	pc, err := storage.NewBoltPieceCompletion(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := pc.Set(metainfo.PieceKey{Index: 3}, gen.Some(true)); err != nil {
		t.Fatal(err)
	}
	pc.Close()
	p := pieceDatabasePath(dir)
	before, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	validatePieceDatabase(dir)
	after, err := os.Stat(p)
	if err != nil {
		t.Fatalf("a healthy piece database was removed: %v", err)
	}
	if before.Size() != after.Size() {
		t.Fatalf("a healthy piece database was rewritten: %d then %d bytes", before.Size(), after.Size())
	}
	if copies, _ := filepath.Glob(p + ".corrupt-*"); len(copies) != 0 {
		t.Fatalf("a healthy piece database was moved aside: %v", copies)
	}
}
