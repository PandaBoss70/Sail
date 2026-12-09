package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	gen "github.com/anacrolix/generics"
	"go.etcd.io/bbolt"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

// The torrent library keeps a map of which pieces are already on disk for each download folder, in a Bolt database at
// <folder>/.torrent.bolt.db. That database is opened without syncing, so an unclean exit or a failing disk can tear it.
// When that happens a background hasher goroutine inside the library writes to it and bbolt panics with "page 3 already
// freed". That panic is not on our call stack, so the recover around restoring a torrent cannot see it: it ends the
// process and the window disappears with nothing in the log. That was his crash at 02:06:21.
//
// pieceDBGuard sits between the library and that database. Every call the library makes goes through it, so a panic is
// caught where it happens: the call returns "not complete", the folder is marked corrupt, the torrents that use it are
// kept in the list as broken, and the database is moved aside and recreated. Hashing carries on; the process lives.
type pieceDBGuard struct {
	dir      string
	inner    storage.PieceCompletion
	onPanic  func(dir, reason string)
	poisoned atomic.Bool
}

// pieceGuardFor returns the guard for a folder, creating it the first time. One guard per folder, because the library
// keeps one database per folder and every torrent in it must go through the same handle.
func pieceGuardFor(dir string, onPanic func(dir, reason string)) *pieceDBGuard {
	key := pieceDBKey(dir)
	pieceGuardsMu.Lock()
	if found, ok := pieceGuards[key]; ok {
		pieceGuardsMu.Unlock()
		return found
	}
	pieceGuardsMu.Unlock()

	// Check the database before anything opens it: a torn database that is only discovered by writing to it is what
	// kills the process. The check is a full consistency pass, not just an open.
	validatePieceDatabase(dir)

	inner, err := storage.NewBoltPieceCompletion(dir)
	if err != nil {
		// Without a usable database the folder still works: the piece map is only a cache of which pieces are already
		// there, and the library re-checks the files without one.
		sailLogC("TORRENT", "the piece database in %s could not be opened (%v); the folder is used without a saved piece map", dir, firstLine(err.Error()))
		inner = storage.NewMapPieceCompletion()
	}
	guard := &pieceDBGuard{dir: dir, inner: inner, onPanic: onPanic}
	pieceGuardsMu.Lock()
	pieceGuards[key] = guard
	pieceGuardsMu.Unlock()
	return guard
}

var (
	pieceGuardsMu sync.Mutex
	pieceGuards   = map[string]*pieceDBGuard{}
	pieceChecked  = map[string]bool{}
)

// pieceDBKey folds the folder name the way Windows compares paths, so the same folder never gets two guards.
func pieceDBKey(dir string) string {
	d := filepath.Clean(dir)
	if filepath.Separator == '\\' {
		d = strings.ToLower(d)
	}
	return d
}

// closePieceGuardFor drops the guard of a folder and closes its database, so the file can be moved aside. The next
// torrent in that folder gets a fresh one.
func closePieceGuardFor(dir string) {
	key := pieceDBKey(dir)
	pieceGuardsMu.Lock()
	found := pieceGuards[key]
	delete(pieceGuards, key)
	delete(pieceChecked, pieceDatabasePath(dir))
	pieceGuardsMu.Unlock()
	if found != nil {
		found.poisoned.Store(true)
		found.closeInner()
	}
}

func (gd *pieceDBGuard) closeInner() {
	defer func() {
		if r := recover(); r != nil {
			sailLogC("TORRENT", "the piece database in %s could not be closed cleanly: %v", gd.dir, r)
		}
	}()
	if gd.inner != nil {
		gd.inner.Close()
	}
}

// poison is the one place a database panic is handled. It runs once per folder: the panic is logged with its stack, the
// torrents using the folder are marked broken, and the database is closed, moved aside and recreated.
func (gd *pieceDBGuard) poison(what string, r any) {
	if !gd.poisoned.CompareAndSwap(false, true) {
		return
	}
	sailLogC("TORRENT", "the piece database in %s panicked while %s: %v\n%s", gd.dir, what, r, debug.Stack())
	reason := fmt.Sprintf("its piece database is corrupt (%v)", r)
	if gd.onPanic != nil {
		gd.onPanic(gd.dir, reason)
	}
	safeGo("reset a corrupt piece database", func() {
		closePieceGuardFor(gd.dir)
		if err := resetPieceDatabaseFile(gd.dir); err != nil {
			sailLogC("TORRENT", "the corrupt piece database in %s could not be moved aside: %v; it is reset at the next start", gd.dir, err)
		}
	})
}

// guard runs one call into the database and turns a panic into a logged, non-fatal answer.
func (gd *pieceDBGuard) guard(what string, fn func()) {
	if gd.poisoned.Load() {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			gd.poison(what, r)
		}
	}()
	fn()
}

// The methods below are the whole of storage.PieceCompletion, plus the optional interfaces the library type-asserts on.
// They must all be implemented here: if one is missing the library stops using that feature for every folder.

func (gd *pieceDBGuard) Get(pk metainfo.PieceKey) (c storage.Completion, err error) {
	gd.guard("reading a piece state", func() {
		c, err = gd.inner.Get(pk)
	})
	if gd.poisoned.Load() {
		// Not complete, no error: the library checks the piece against the file on disk instead of dying.
		return storage.Completion{}, nil
	}
	return c, err
}

func (gd *pieceDBGuard) Set(pk metainfo.PieceKey, complete gen.Option[bool]) (err error) {
	gd.guard("saving a piece state", func() {
		err = gd.inner.Set(pk, complete)
	})
	if gd.poisoned.Load() {
		return nil
	}
	return err
}

func (gd *pieceDBGuard) SetBatch(changes []storage.PieceCompletionChange) (err error) {
	if b, ok := gd.inner.(storage.PieceCompletionBatchSetter); ok {
		gd.guard("saving piece states", func() {
			err = b.SetBatch(changes)
		})
	} else {
		for _, ch := range changes {
			if e := gd.Set(ch.Key, gen.Some(ch.Complete)); e != nil {
				err = e
				break
			}
		}
	}
	if gd.poisoned.Load() {
		return nil
	}
	return err
}

func (gd *pieceDBGuard) Checkpoint(keys []metainfo.PieceKey) (err error) {
	if c, ok := gd.inner.(storage.PieceCompletionCheckpointer); ok {
		gd.guard("saving the pieces it just checked", func() {
			err = c.Checkpoint(keys)
		})
	}
	if gd.poisoned.Load() {
		return nil
	}
	return err
}

func (gd *pieceDBGuard) DeleteTorrent(h metainfo.Hash) (err error) {
	if d, ok := gd.inner.(storage.PieceCompletionTorrentDeleter); ok {
		gd.guard("forgetting a removed torrent", func() {
			err = d.DeleteTorrent(h)
		})
	}
	if gd.poisoned.Load() {
		return nil
	}
	return err
}

// Persistent keeps the library's normal behaviour: it still asks for a checkpoint once pieces are checked, instead of
// assuming every piece is written through.
func (gd *pieceDBGuard) Persistent() bool { return true }

// Close is called when a storage client for the folder closes. It checkpoints but leaves the database open, because the
// other torrents in the same folder are still using it; closing it here would take their piece map away mid-run.
func (gd *pieceDBGuard) Close() error {
	if c, ok := gd.inner.(storage.PieceCompletionCheckpointer); ok && !gd.poisoned.Load() {
		gd.guard("saving piece states on close", func() {
			c.Checkpoint(nil)
		})
	}
	return nil
}

// validatePieceDatabase runs a full consistency check on a folder's piece database before anything opens it for use.
// A database that fails is moved aside, so the library starts a fresh one and the files are checked again. Data files
// are never touched.
func validatePieceDatabase(dir string) {
	p := pieceDatabasePath(dir)
	pieceGuardsMu.Lock()
	if pieceChecked[p] {
		pieceGuardsMu.Unlock()
		return
	}
	pieceChecked[p] = true
	pieceGuardsMu.Unlock()
	if _, err := os.Stat(p); err != nil {
		return
	}
	bad := ""
	db, err := bbolt.Open(p, 0o660, &bbolt.Options{Timeout: time.Second})
	if err != nil {
		if errors.Is(err, bbolt.ErrTimeout) {
			// Another Sail is using it. Leave it alone: that is not corruption.
			sailLogC("TORRENT", "the piece database %s is in use by another program; it is left as it is", p)
			return
		}
		bad = err.Error()
	} else {
		cerr := db.View(func(tx *bbolt.Tx) error {
			for e := range tx.Check() {
				if e != nil {
					return e
				}
			}
			return nil
		})
		db.Close()
		if cerr != nil {
			bad = cerr.Error()
		}
	}
	if bad == "" {
		return
	}
	aside := p + ".corrupt-" + time.Now().Format("20060102-150405")
	if err := os.Rename(p, aside); err != nil {
		sailLogC("TORRENT", "the piece database %s is corrupt (%s) and could not be moved aside: %v; it is deleted", p, firstLine(bad), err)
		os.Remove(p)
		return
	}
	sailLogC("TORRENT", "the piece database %s is corrupt (%s); it is moved to %s and recreated, and the files are checked again", p, firstLine(bad), filepath.Base(aside))
}

// resetPieceDatabaseFile moves a folder's piece database aside so the library creates a new one.
func resetPieceDatabaseFile(dir string) error {
	p := pieceDatabasePath(dir)
	if _, err := os.Stat(p); err != nil {
		return nil
	}
	aside := p + ".corrupt-" + time.Now().Format("20060102-150405")
	if err := os.Rename(p, aside); err != nil {
		return fmt.Errorf("%s could not be moved aside: %w", p, err)
	}
	sailLogC("TORRENT", "the corrupt piece database %s is moved to %s and recreated; the files are checked again", p, filepath.Base(aside))
	return nil
}

// fileStorage is the storage for one download folder: the library's file storage with the guarded piece database.
func (e *torrentEngine) fileStorage(dir string) storage.ClientImplCloser {
	return storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir:   dir,
		PieceCompletion: pieceGuardFor(dir, e.pieceDatabasePanicked),
	})
}

// pieceDatabasePanicked keeps the torrents of a corrupt folder in the list as broken instead of letting them run
// against a database that cannot be used. Their files are untouched; the reason is shown next to each one.
func (e *torrentEngine) pieceDatabasePanicked(dir, reason string) {
	// This runs inside the library's hashing goroutine, which holds its own locks while it marks a piece complete.
	// Nothing here may wait on those locks, so the work moves to its own goroutine.
	safeGo("keep the torrents of a corrupt piece database as broken", func() {
		e.mu.Lock()
		var ts []*torrent.Torrent
		for _, t := range e.orderedLocked() {
			h := t.InfoHash().HexString()
			if e.dirs[h] != "" && pieceDBKey(e.dirs[h]) != pieceDBKey(dir) {
				continue
			}
			if e.dirs[h] == "" && pieceDBKey(e.dir) != pieceDBKey(dir) {
				continue
			}
			e.markBroken(savedTorrent{
				Hash: h, Name: e.names[h], Dir: e.dirs[h], Paused: e.paused[h], NoUpload: e.noUpload[h],
				Seq: e.seq[h], Cat: e.cats[h], File: e.torrentFile[h], Skip: e.skipSaved[h],
				Down: e.limits[h][0], Up: e.limits[h][1],
			}, reason)
			ts = append(ts, t)
		}
		if len(ts) > 0 {
			sailLogC("TORRENT", "%d torrent(s) in %s are kept in the list as broken: %s", len(ts), dir, reason)
			e.persistLocked()
		}
		e.mu.Unlock()
		for _, t := range ts {
			t.Drop()
		}
	})
}
