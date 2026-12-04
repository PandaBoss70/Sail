package main

import (
	"encoding/json"
	"github.com/anacrolix/torrent/storage"
	"os"
	"path/filepath"
	"sort"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// Saved torrents survive a restart: one small JSON list plus a copy of each .torrent file.
type savedTorrent struct {
	Hash     string   `json:"hash"`
	Paused   bool     `json:"paused"`
	NoUpload bool     `json:"noUpload"`
	Skip     []int    `json:"skip"`
	Name     string   `json:"name,omitempty"`
	Dir      string   `json:"dir,omitempty"`
	Seq      bool     `json:"seq,omitempty"`
	Down     int64    `json:"down,omitempty"`
	Up       int64    `json:"up,omitempty"`
	Cat      string   `json:"cat,omitempty"`
	File     string   `json:"file,omitempty"`  // .torrent file saved next to the download
	Found    []string `json:"found,omitempty"` // macOS: files that were already in the folder; never marked as downloaded
}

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
		for p := range e.found[h] {
			st.Found = append(st.Found, p)
		}
		sort.Strings(st.Found)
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
	data, _ := json.MarshalIndent(list, "", " ")
	tmp := e.storePath() + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		os.Rename(tmp, e.storePath())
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

// Restore re-adds saved torrents. It starts the engine only when there is something saved.
func (e *torrentEngine) Restore() {
	data, err := os.ReadFile(e.storePath())
	if err != nil {
		return
	}
	var list []savedTorrent
	if json.Unmarshal(data, &list) != nil || len(list) == 0 {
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
	e.mu.Lock()
	defer e.mu.Unlock()
	c, err := e.start()
	if err != nil {
		return
	}
	for _, s := range list {
		f, err := os.Open(filepath.Join(e.stateDir, "torrents", s.Hash+".torrent"))
		if err != nil {
			continue
		}
		mi, err := metainfo.Load(f)
		f.Close()
		if err != nil {
			continue
		}
		spec := specFromMeta(mi)
		if s.Dir != "" {
			spec.Storage = storage.NewFile(s.Dir)
			if e.dirs == nil {
				e.dirs = map[string]string{}
			}
			e.dirs[s.Hash] = s.Dir
		}
		t, _, err := c.AddTorrentSpec(spec)
		if err != nil {
			continue
		}
		<-t.GotInfo()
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
		if len(s.Found) > 0 {
			if e.found == nil {
				e.found = map[string]map[string]bool{}
			}
			e.found[s.Hash] = map[string]bool{}
			for _, p := range s.Found {
				e.found[s.Hash][p] = true
			}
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
	}
}
