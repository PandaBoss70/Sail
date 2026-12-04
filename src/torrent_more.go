package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"
)

// SetLimits sets a per-torrent speed limit in KB/s (0 = no limit).
func (e *torrentEngine) SetLimits(hash string, downKB, upKB int64) error {
	if downKB < 0 || upKB < 0 || downKB > 10_000_000 || upKB > 10_000_000 {
		return errors.New("invalid limit")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.find(hash)
	if t == nil {
		return errors.New("torrent not found")
	}
	if e.limits == nil {
		e.limits = map[string][2]int64{}
	}
	e.limits[hash] = [2]int64{downKB, upKB}
	e.applyLimitsLocked(hash, t)
	e.persistLocked()
	return nil
}

func (e *torrentEngine) applyLimitsLocked(hash string, t *torrent.Torrent) {
	l := e.limits[hash]
	mk := func(kb int64) *rate.Limiter {
		if kb <= 0 {
			return rate.NewLimiter(rate.Inf, 0)
		}
		b := int(kb * 1024)
		if b < 64<<10 {
			b = 64 << 10
		}
		return rate.NewLimiter(rate.Limit(kb*1024), b)
	}
	t.SetRateLimiters(mk(l[0]), mk(l[1]))
}

// SetSequential makes a torrent fetch pieces in order (needed for watching while it downloads).
func (e *torrentEngine) SetSequential(hash string, on bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.find(hash) == nil {
		return errors.New("torrent not found")
	}
	if e.seq == nil {
		e.seq = map[string]bool{}
	}
	e.seq[hash] = on
	if on {
		e.startSeqLoopLocked()
	}
	e.persistLocked()
	return nil
}

func (e *torrentEngine) startSeqLoopLocked() {
	if e.seqStop != nil {
		return
	}
	stop := make(chan struct{})
	e.seqStop = stop
	go func() {
		tk := time.NewTicker(time.Second)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				e.mu.Lock()
				if e.client != nil {
					for _, t := range e.client.Torrents() {
						if e.seq[t.InfoHash().HexString()] && t.Info() != nil {
							seqPrioritize(t, 16)
						}
					}
				}
				e.mu.Unlock()
			}
		}
	}()
}

// seqPrioritize raises the first n missing pieces of the wanted files.
func seqPrioritize(t *torrent.Torrent, n int) {
	np := t.NumPieces()
	want := make([]bool, np)
	for _, f := range t.Files() {
		if f.Priority() == torrent.PiecePriorityNone {
			continue
		}
		for i := f.BeginPieceIndex(); i < f.EndPieceIndex() && i < np; i++ {
			want[i] = true
		}
	}
	left := n
	for i := 0; i < np && left > 0; i++ {
		if !want[i] || t.PieceState(i).Complete {
			continue
		}
		t.Piece(i).SetPriority(torrent.PiecePriorityHigh)
		left--
	}
}

// SetCategory labels a torrent (empty clears the label).
func (e *torrentEngine) SetCategory(hash, name string) error {
	name = strings.TrimSpace(name)
	if len(name) > 60 {
		return errors.New("category name too long")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.find(hash) == nil {
		return errors.New("torrent not found")
	}
	if e.cats == nil {
		e.cats = map[string]string{}
	}
	if name == "" {
		delete(e.cats, hash)
	} else {
		e.cats[hash] = name
	}
	e.persistLocked()
	return nil
}

// Relocate re-adds a torrent, optionally moving its files to a new folder first.
// With the same folder and move=false it works as a reannounce: the torrent contacts its trackers again.
func (e *torrentEngine) Relocate(hash, newDir string, move bool) error {
	e.mu.Lock()
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		e.mu.Unlock()
		return errors.New("torrent not ready")
	}
	if torrentNoReplace {
		// macOS: a torrent that is being checked, or whose folder holds different files, is never moved or re-added;
		// the check and what follows happen under this one hold of e.mu.
		if err := e.blockedLocked(hash); err != nil {
			e.mu.Unlock()
			return err
		}
	}
	oldDir := e.dirOf(hash)
	if newDir == "" {
		newDir = oldDir
	}
	var rel []string
	skip := map[int]bool{}
	for i, f := range t.Files() {
		rel = append(rel, f.Path())
		if f.Priority() == torrent.PiecePriorityNone {
			skip[i] = true
		}
	}
	moving := move && filepath.Clean(newDir) != filepath.Clean(oldDir)
	if moving && torrentNoReplace {
		// macOS: nothing already in the new folder is replaced, and files of the right size already there (a copy
		// moved by hand) are used only when every piece that touches them matches. Otherwise the torrent stays
		// where it is. A file already there keeps its place; the torrent's own copy is then left in the old folder.
		existing, err := torrentPlacement(t, newDir, skip)
		if err != nil {
			e.mu.Unlock()
			return err
		}
		if len(existing) > 0 {
			// The check reads whole files, so it runs without e.mu: the list, playback and other torrents go on.
			// Meanwhile the torrent shows "checking" and the API allows only Remove for it.
			if e.relocating == nil {
				e.relocating = map[string]bool{}
			}
			e.relocating[hash] = true
			e.mu.Unlock()
			where := func(i int) []string {
				if existing[i] {
					p, _ := safeTorrentPath(newDir, rel[i])
					return []string{p}
				}
				p, _ := safeTorrentPath(oldDir, rel[i])
				return []string{p, p + ".part"}
			}
			verr := relocateVerify(t, existing, where, nil)
			e.mu.Lock()
			if e.find(hash) != t || !e.relocating[hash] || e.dirOf(hash) != oldDir {
				// Removed (or removed and added again) while it was checked: this move is void.
				e.mu.Unlock()
				return errors.New(errTorrentChanged)
			}
			delete(e.relocating, hash)
			if verr != nil {
				e.mu.Unlock()
				return verr
			}
			// The folder may have changed during the check: anything new at a name is refused.
			again, err := torrentPlacement(t, newDir, skip)
			if err == nil && len(again) != len(existing) {
				err = errors.New(errTorrentNameTaken)
			}
			for i := range again {
				if !existing[i] {
					err = errors.New(errTorrentNameTaken)
				}
			}
			if err != nil {
				e.mu.Unlock()
				return err
			}
		}
	}
	defer e.mu.Unlock()
	mi := t.Metainfo()
	t.Drop()
	if moving {
		// A file that is not finished is stored as name.part; it moves too.
		for _, r0 := range rel {
			for _, r := range []string{r0, r0 + ".part"} {
				from, err1 := safeTorrentPath(oldDir, r)
				to, err2 := safeTorrentPath(newDir, r)
				if err1 != nil || err2 != nil {
					continue
				}
				if _, err := os.Stat(from); err != nil {
					continue
				}
				os.MkdirAll(filepath.Dir(to), 0o755)
				torrentMoveFile(from, to)
			}
		}
	}
	spec := specFromMeta(&mi)
	spec.Storage = storage.NewFile(newDir)
	nt, _, err := e.client.AddTorrentSpec(spec)
	if err != nil {
		return err
	}
	<-nt.GotInfo()
	if e.dirs == nil {
		e.dirs = map[string]string{}
	}
	e.dirs[hash] = newDir
	for i, f := range nt.Files() {
		if skip[i] || e.paused[hash] {
			f.SetPriority(torrent.PiecePriorityNone)
		} else {
			f.SetPriority(torrent.PiecePriorityNormal)
		}
	}
	if e.noUpload[hash] {
		nt.DisallowDataUpload()
	}
	e.applyLimitsLocked(hash, nt)
	e.persistLocked()
	return nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(to)
		return err
	}
	return out.Close()
}
