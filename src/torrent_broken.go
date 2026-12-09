package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

	"github.com/anacrolix/torrent"
)

// A saved torrent record that cannot be restored. It stays in the list, marked with the reason, so the user can see what
// is wrong and remove it. Before this, a record that failed to parse or whose files were gone was logged and dropped,
// and a panic inside the torrent library took the whole program down with it.
type brokenTorrent struct {
	Saved  savedTorrent
	Reason string
}

// markBroken records a saved torrent that could not be restored. The caller holds the engine lock.
func (e *torrentEngine) markBroken(s savedTorrent, reason string) {
	if e.broken == nil {
		e.broken = map[string]brokenTorrent{}
	}
	e.broken[s.Hash] = brokenTorrent{Saved: s, Reason: reason}
}

// brokenLocked turns the broken records into list entries. The caller holds the engine lock.
func (e *torrentEngine) brokenLocked() []torrentInfo {
	out := make([]torrentInfo, 0, len(e.broken))
	for h, b := range e.broken {
		name := b.Saved.Name
		if name == "" {
			name = h
			if len(name) > 8 {
				name = name[:8]
			}
		}
		out = append(out, torrentInfo{
			Hash:       h,
			Name:       name,
			Dir:        b.Saved.Dir,
			Status:     "error",
			Broken:     b.Reason,
			ETA:        -1,
			Files:      []torrentFileInfo{},
			PeerList:   []torrentPeerInfo{},
			Trackers:   []torrentTrackerInfo{},
			Sequential: b.Saved.Seq,
			Category:   b.Saved.Cat,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// brokenList is the same list for callers that do not already hold the lock.
func (e *torrentEngine) brokenList() []torrentInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.brokenLocked()
}

// clearBrokenLocked drops a broken record. It reports whether the hash was one of them.
func (e *torrentEngine) clearBrokenLocked(hash string) bool {
	if _, ok := e.broken[hash]; !ok {
		return false
	}
	delete(e.broken, hash)
	return true
}

// saveWithoutLocked rewrites the saved list without one record. Used when the engine never started, so there is no live
// torrent list to save from.
func (e *torrentEngine) saveWithoutLocked(hash string) {
	var list []savedTorrent
	if data, err := os.ReadFile(e.storePath()); err == nil {
		// A damaged list reads as empty and is replaced by the records that could be read.
		json.Unmarshal(data, &list)
	}
	kept := make([]savedTorrent, 0, len(list))
	for _, s := range list {
		if s.Hash != hash {
			kept = append(kept, s)
		}
	}
	data, err := json.MarshalIndent(kept, "", " ")
	if err == nil {
		if err = writeStateFileBytes(e.storePath(), data); err != nil {
			sailLogC("TORRENT", "the saved torrent list could not be written: %v", err)
		}
	}
	if validTorrentHash(hash) {
		// Only a real hash names a saved copy. A junk record must never turn into a path outside the folder.
		os.Remove(filepath.Join(e.stateDir, "torrents", hash+".torrent"))
	}
}

// restoreOneSafe restores one saved torrent and, if it cannot be restored, keeps it in the list as broken. One bad record
// costs that record, not the process and not the rest of the list.
func (e *torrentEngine) restoreOneSafe(c *torrent.Client, s savedTorrent) {
	if err := e.restoreOne(c, s); err != nil {
		e.mu.Lock()
		e.markBroken(s, err.Error())
		e.mu.Unlock()
		sailLogC("TORRENT", "saved torrent %s is kept in the list as broken: %s", s.Hash, firstLine(err.Error()))
	}
}
