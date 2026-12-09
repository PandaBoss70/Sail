package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// Saved torrents survive a restart: one small JSON list plus a copy of each .torrent file.
type savedTorrent struct {
	Hash     string `json:"hash"`
	Paused   bool   `json:"paused"`
	NoUpload bool   `json:"noUpload"`
	Skip     []int  `json:"skip"`
	Name     string `json:"name,omitempty"`
	Dir      string `json:"dir,omitempty"`
	Seq      bool   `json:"seq,omitempty"`
	Down     int64  `json:"down,omitempty"`
	Up       int64  `json:"up,omitempty"`
	Cat      string `json:"cat,omitempty"`
	File     string `json:"file,omitempty"` // .torrent file saved next to the download
}

// torrentRestoreInfoWait bounds the wait for a saved torrent's metadata. The metadata of a saved torrent is inside its
// own .torrent file and arrives at once; the wait only matters for a file that has none, which would otherwise hold the
// engine's lock for ever and freeze every torrent screen.
const torrentRestoreInfoWait = 5 * time.Second

func (e *torrentEngine) storePath() string { return filepath.Join(e.stateDir, "torrents.json") }

// persistLocked writes the list; the caller holds e.mu.
func (e *torrentEngine) persistLocked() {
	if e.stateDir == "" || e.client == nil {
		return
	}
	os.MkdirAll(filepath.Join(e.stateDir, "torrents"), 0o700)
	var list []savedTorrent
	for _, t := range e.orderedLocked() {
		h := t.InfoHash().HexString()
		if e.pending[h] || t.Info() == nil {
			continue
		}
		if b, err := bencode.Marshal(t.Metainfo()); err == nil {
			os.WriteFile(filepath.Join(e.stateDir, "torrents", h+".torrent"), b, 0o600)
		}
		st := savedTorrent{Hash: h, Paused: e.paused[h], NoUpload: e.noUpload[h], Name: e.names[h], Dir: e.dirs[h], Seq: e.seq[h], Down: e.limits[h][0], Up: e.limits[h][1], Cat: e.cats[h], File: e.torrentFile[h]}
		for i, f := range t.Files() {
			if f.Priority() == torrent.PiecePriorityNone && !e.paused[h] && !e.queued[h] {
				st.Skip = append(st.Skip, i)
			}
		}
		if e.paused[h] {
			st.Skip = e.skipSaved[h]
		} else if e.queued[h] {
			st.Skip = e.qSkip[h]
		}
		list = append(list, st)
	}
	for _, b := range e.broken {
		list = append(list, b.Saved)
	}
	data, err := json.MarshalIndent(list, "", " ")
	if err == nil {
		// Atomic: the old list stays readable until the new one is on the disk, so a crash while saving cannot leave a
		// half-written list that the next start has to throw away.
		if err = writeStateFileBytes(e.storePath(), data); err != nil {
			sailLogC("TORRENT", "the saved torrent list could not be written: %v", err)
		}
	}
	// remove copies of torrents that are gone
	keep := map[string]bool{}
	for _, s := range list {
		keep[s.Hash+".torrent"] = true
	}
	if ents, err := os.ReadDir(filepath.Join(e.stateDir, "torrents")); err == nil {
		for _, en := range ents {
			if !keep[en.Name()] {
				os.Remove(filepath.Join(e.stateDir, "torrents", en.Name()))
			}
		}
	}
}

// validTorrentHash accepts the lower-case hex form Sail writes. Anything else in the list is not something Sail wrote
// and is skipped instead of being used as a file name.
func validTorrentHash(h string) bool {
	if len(h) != 40 || strings.ToLower(h) != h {
		return false
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Restore re-adds saved torrents. It starts the engine only when there is something saved.
//
// Nothing in here may end the program. A list that cannot be read is moved aside as torrents.json.corrupt-<stamp> with
// one line in the log and Sail opens without torrents; a single entry that cannot be restored is logged and skipped
// while every other entry still comes back. This runs in its own goroutine while the main window is being created, so a
// panic here used to take the whole process down with nothing in the log.
func (e *torrentEngine) Restore() {
	defer func() {
		if r := recover(); r != nil {
			sailLogC("TORRENT", "restoring the saved torrents stopped by a panic: %v\n%s", r, debug.Stack())
		}
	}()
	var list []savedTorrent
	if found, _ := readStateFileJSON(e.storePath(), "TORRENT", "the saved torrent list", &list); !found || len(list) == 0 {
		e.sweepStreamCache()
		return
	}
	// "Stream only" data never survives a restart: those torrents are dropped and the cache folder is emptied.
	kept := list[:0]
	for _, s := range list {
		if !e.inStreamRoot(s.Dir) {
			kept = append(kept, s)
		}
	}
	list = kept
	e.sweepStreamCache()
	// The engine's lock is taken only to start it and again for each entry, never for the whole restore: a torrent
	// that takes a moment must not block the torrent screens while the window is opening.
	e.mu.Lock()
	c, err := e.start()
	e.mu.Unlock()
	if err != nil {
		sailLogC("TORRENT", "the saved torrents were not restored: the engine did not start: %v", err)
		return
	}
	for _, s := range list {
		e.restoreOneSafe(c, s)
	}
}

// The lock is released by a defer, so a panic here cannot leave the engine locked either.
// restoreOne re-adds one saved torrent. It returns why the record could not be restored, so the caller can keep it in
// the list as broken instead of losing it.
func (e *torrentEngine) restoreOne(c *torrent.Client, s savedTorrent) (err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			sailLogC("TORRENT", "saved torrent %s was skipped: restoring it failed: %v\n%s", s.Hash, r, debug.Stack())
			err = fmt.Errorf("restoring it failed: %v", r)
		}
	}()
	if !validTorrentHash(s.Hash) {
		sailLogC("TORRENT", "a saved torrent entry was skipped: %q is not a torrent hash", s.Hash)
		return fmt.Errorf("%q is not a torrent hash", s.Hash)
	}
	file := filepath.Join(e.stateDir, "torrents", s.Hash+".torrent")
	f, err := os.Open(file)
	if err != nil {
		sailLogC("TORRENT", "saved torrent %s was skipped: %s could not be opened: %v", s.Hash, filepath.Base(file), err)
		return fmt.Errorf("%s could not be opened: %v", filepath.Base(file), err)
	}
	mi, err := metainfo.Load(f)
	f.Close()
	if err != nil {
		sailLogC("TORRENT", "saved torrent %s was skipped: %s could not be read: %v", s.Hash, filepath.Base(file), err)
		return fmt.Errorf("%s could not be read: %v", filepath.Base(file), err)
	}
	if hasV1, hasV2, err := torrentInfoShape(mi); err != nil {
		sailLogC("TORRENT", "saved torrent %s was skipped: its info dictionary could not be read: %v", s.Hash, err)
		return fmt.Errorf("its info dictionary could not be read: %v", err)
	} else if !hasV1 {
		sailLogC("TORRENT", "saved torrent %s was skipped: it is v2-only, which this engine cannot download", s.Hash)
		return fmt.Errorf("it is v2-only, which this engine cannot download")
	} else if hasV2 {
		sailLogC("TORRENT", "saved torrent %s is a hybrid v1+v2 torrent; it is restored with its v1 data", s.Hash)
	}
	if s.Dir != "" {
		if st, err := os.Stat(s.Dir); err != nil || !st.IsDir() {
			// Kept exactly as saved: a folder on a drive that is not plugged in right now must come back to that folder,
			// not start downloading into the default one.
			// Marked broken rather than added: the files are not there, so the entry can only sit at 0% and pretend to
			// download into a folder that does not exist. The folder it was saved with is kept in the record, so
			// plugging the drive back in and restoring again picks it up.
			sailLogC("TORRENT", "saved torrent %s is marked broken: its folder %s is not there", s.Hash, s.Dir)
			return fmt.Errorf("its folder %s is not there", s.Dir)
		}
	}
	if s.Dir != "" {
		if e.dirs == nil {
			e.dirs = map[string]string{}
		}
		e.dirs[s.Hash] = s.Dir
	}
	t, err, failure := e.addSavedTorrent(c, mi, s.Hash, s.Dir)
	if failure != "" || err != nil {
		why := failure
		if why == "" && err != nil {
			why = err.Error()
		}
		if !looksCorruptPieceDB(why) {
			sailLogC("TORRENT", "saved torrent %s was skipped: it could not be added again: %s", s.Hash, firstLine(why))
			return fmt.Errorf("it could not be added again: %s", firstLine(why))
		}
		// The piece map of this folder is corrupt: the torrent library panics inside its own database when it writes
		// to it, and before this reset that panic was what stopped Sail from opening at all. The map is a cache of
		// which pieces are already on disk, so throwing it away is safe: Sail checks the files again.
		dbDir := s.Dir
		if dbDir == "" {
			dbDir = e.dir
		}
		db := pieceDatabasePath(dbDir)
		sailLogC("TORRENT", "saved torrent %s: its piece database %s is corrupt (%s); it is reset and the torrent is restored again", s.Hash, db, firstLine(why))
		if rerr := e.resetPieceDatabase(s.Hash, db); rerr != nil {
			sailLogC("TORRENT", "saved torrent %s was skipped: its piece database could not be reset: %v", s.Hash, rerr)
			return fmt.Errorf("its piece database could not be reset: %v", rerr)
		}
		t, err, failure = e.addSavedTorrent(c, mi, s.Hash, s.Dir)
		if failure != "" || err != nil {
			if failure == "" && err != nil {
				failure = err.Error()
			}
			sailLogC("TORRENT", "saved torrent %s was skipped: it still failed after its piece database was reset: %s", s.Hash, firstLine(failure))
			return fmt.Errorf("it still failed after its piece database was reset: %s", firstLine(failure))
		}
		sailLogC("TORRENT", "saved torrent %s was restored after its piece database was reset; Sail checks which pieces it already has", s.Hash)
	}
	// The metadata of a saved torrent is inside its .torrent file, so this returns at once. A file without one would
	// block here for ever while holding the engine's lock, so the wait is bounded and the torrent is kept without
	// starting.
	select {
	case <-t.GotInfo():
	case <-time.After(torrentRestoreInfoWait):
		sailLogC("TORRENT", "saved torrent %s has no metadata after %s; it stays in the list without starting", s.Hash, torrentRestoreInfoWait)
	}
	skip := map[int]bool{}
	for _, i := range s.Skip {
		skip[i] = true
	}
	if e.skipSaved == nil {
		e.skipSaved = map[string][]int{}
	}
	e.skipSaved[s.Hash] = s.Skip
	e.order = append(e.order, s.Hash)
	if s.Name != "" {
		if e.names == nil {
			e.names = map[string]string{}
		}
		e.names[s.Hash] = s.Name
	}
	for i, f := range t.Files() {
		if skip[i] || s.Paused {
			f.SetPriority(torrent.PiecePriorityNone)
		} else {
			f.SetPriority(torrent.PiecePriorityNormal)
		}
	}
	if s.Paused {
		if e.paused == nil {
			e.paused = map[string]bool{}
		}
		e.paused[s.Hash] = true
		e.applyPauseNetLocked(s.Hash, t, true)
	}
	if s.Seq {
		if e.seq == nil {
			e.seq = map[string]bool{}
		}
		e.seq[s.Hash] = true
		e.startSeqLoopLocked()
	}
	if s.Down > 0 || s.Up > 0 {
		if e.limits == nil {
			e.limits = map[string][2]int64{}
		}
		e.limits[s.Hash] = [2]int64{s.Down, s.Up}
		e.applyLimitsLocked(s.Hash, t)
	}
	if s.File != "" {
		if e.torrentFile == nil {
			e.torrentFile = map[string]string{}
		}
		e.torrentFile[s.Hash] = s.File
	}
	if s.Cat != "" {
		if e.cats == nil {
			e.cats = map[string]string{}
		}
		e.cats[s.Hash] = s.Cat
	}
	if s.NoUpload {
		if e.noUpload == nil {
			e.noUpload = map[string]bool{}
		}
		e.noUpload[s.Hash] = true
		t.DisallowDataUpload()
	}
	return nil
}

// pieceDatabasePath is where the torrent library keeps the piece map of a download folder.
func pieceDatabasePath(dir string) string { return filepath.Join(dir, ".torrent.bolt.db") }

// looksCorruptPieceDB reports whether a restore failure comes from the piece database rather than from the torrent.
// The message from his log was "page 3 already freed", which is the library's database panicking.
func looksCorruptPieceDB(msg string) bool {
	low := strings.ToLower(msg)
	for _, s := range []string{"already freed", "invalid database", "freelist", "checksum", "bbolt", "unexpected page", "invalid page", "database not open", "cannot allocate memory in static"} {
		if strings.Contains(low, s) {
			return true
		}
	}
	return false
}

// firstLine keeps one line of a long panic message for the log.
func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}

// addTorrentForRestore is the library call a test can replace, so the panic path is covered without a real corrupt
// database.
var addTorrentForRestore = func(c *torrent.Client, spec *torrent.TorrentSpec) (*torrent.Torrent, error) {
	t, _, err := c.AddTorrentSpec(spec)
	return t, err
}

// addSavedTorrent adds a saved torrent, turning a panic from the torrent library into a failure the caller can act on.
func (e *torrentEngine) addSavedTorrent(c *torrent.Client, mi *metainfo.MetaInfo, hash, dir string) (t *torrent.Torrent, err error, failure string) {
	defer func() {
		if r := recover(); r != nil {
			failure = fmt.Sprintf("%v", r)
		}
	}()
	spec := specFromMeta(mi)
	if dir != "" {
		spec.Storage = e.fileStorage(dir)
	}
	t, err = addTorrentForRestore(c, spec)
	return t, err, ""
}

// resetPieceDatabase drops the torrent, deletes its corrupt piece map and lets the next add create a fresh one. Only the
// map is deleted, never a data file: a lost piece map means Sail checks the files again.
func (e *torrentEngine) resetPieceDatabase(hash, db string) error {
	if t := e.find(hash); t != nil {
		t.Drop()
	}
	// The database handle has to be released before the file can be moved on Windows, and the folder gets a fresh
	// guard, so the next add starts a new map.
	closePieceGuardFor(filepath.Dir(db))
	aside := db + ".corrupt-" + time.Now().Format("20060102-150405")
	if err := os.Rename(db, aside); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		// A database that cannot be moved is deleted in place: either way the next add starts a new one.
		if rerr := os.Remove(db); rerr != nil && !os.IsNotExist(rerr) {
			return rerr
		}
		return nil
	}
	// The corrupt map is kept next to the fresh one: it is small, it is the only evidence of what went wrong, and the
	// user can delete it whenever they like.
	return nil
}
