package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anacrolix/torrent"
)

// Watching a torrent while it downloads. Two modes:
//   - watch: a normal saved download; the player reads the file while it is still downloading (nothing is deleted).
//   - temp ("Stream only"): the data goes to a private cache folder inside Sail's data folder, nothing is uploaded,
//     and when the player closes the user chooses Keep (the data becomes a normal download) or Delete.
type torrentStreamState struct {
	File     int
	Temp     bool
	Closed   bool // the player has closed; the user has to choose Keep or Delete
	Probed   bool // this file has already been given its window for a first byte
	ProbedAt time.Time
	NoData   bool   // no peer delivered a byte and discovery found nothing alive: the card says so
	Note     string // progress line for the watch card while peers are being looked for
	Served   int64  // bytes handed to the player; >0 means something really played/was read
}

func (e *torrentEngine) streamRoot() string { return filepath.Join(e.stateDir, "stream-cache") }

// inStreamRoot reports whether dir is inside the private stream cache (and not the cache folder itself).
func (e *torrentEngine) inStreamRoot(dir string) bool {
	if dir == "" || e.stateDir == "" {
		return false
	}
	rel, err := filepath.Rel(e.streamRoot(), filepath.Clean(dir))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// dropStreamLocked forgets a stream and deletes its private cache folder. Caller holds e.mu.
func (e *torrentEngine) dropStreamLocked(hash string) {
	st := e.streams[hash]
	delete(e.streams, hash)
	if st == nil || !st.Temp {
		return
	}
	if d := e.dirs[hash]; e.inStreamRoot(d) {
		_ = os.RemoveAll(d)
	}
}

// sweepStreamCache removes everything left in the stream cache by an earlier run.
func (e *torrentEngine) sweepStreamCache() {
	if e.stateDir == "" {
		return
	}
	_ = os.RemoveAll(e.streamRoot())
}

// StreamStart prepares a torrent for watching. temp = "Stream only".
func (e *torrentEngine) StreamStart(hash string, idx int, temp bool) error {
	e.mu.Lock()
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		e.mu.Unlock()
		return errors.New("torrent not ready")
	}
	files := t.Files()
	if idx < 0 || idx >= len(files) {
		e.mu.Unlock()
		return errors.New("file not found")
	}
	size := files[idx].Length()
	pending := e.pending[hash]
	set := e.set
	e.mu.Unlock()
	if temp {
		if !pending {
			return errors.New("Stream only works on a torrent that has not been added yet")
		}
		if size > int64(set.cacheGB())<<30 {
			return errors.New("This file is larger than the streaming cache size in Settings.")
		}
		skip := map[int]bool{}
		for i := range files {
			if i != idx {
				skip[i] = true
			}
		}
		dir := filepath.Join(e.streamRoot(), hash)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := e.Start(hash, skip, dir); err != nil {
			return err
		}
		if err := e.SetSeeding(hash, false); err != nil {
			return err
		}
	} else {
		e.mu.Lock()
		files[idx].SetPriority(torrent.PiecePriorityNormal)
		e.mu.Unlock()
	}
	_ = e.SetSequential(hash, true)
	e.ForceStart(hash)
	e.mu.Lock()
	if e.streams == nil {
		e.streams = map[string]*torrentStreamState{}
	}
	e.streams[hash] = &torrentStreamState{File: idx, Temp: temp, Note: "Looking for peers for this file\u2026"}
	e.mu.Unlock()
	// First-attempt readiness: ask trackers/DHT and re-dial known peers now, before the player
	// asks for its first byte, instead of discovering at 0 peers that the library's announce is
	// backed off. The second Watch attempt used to work only because discovery had caught up.
	e.recoverPeersAsync(hash, "watch starting", true)
	return nil
}

// videoNames lists the display path of every file, for choosing the next episode.
func (e *torrentEngine) videoNames(hash string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		return nil
	}
	var out []string
	for _, f := range t.Files() {
		out = append(out, f.DisplayPath())
	}
	return out
}

// playerSubExtra is what the subtitle panel needs from the settings and the torrent: the user's languages as
// the panel names them, and the subtitle files the torrent already carries.
func (a *App) playerSubExtra(hash string, cur int) (langs []string, files []mpvSubFile) {
	a.mu.Lock()
	langs = subLangsFromCfg(a.state.TorrentCfg)
	a.mu.Unlock()
	e := a.torrentEngine()
	names := e.videoNames(hash)
	if cur < 0 || cur >= len(names) {
		return langs, e.subFiles(hash)
	}
	return langs, subFilesForVideo(names, names[cur])
}

// subFilesForVideo keeps the subtitle files that belong to the video being played, so a pack offers the episode
// on screen its own rows instead of every episode's files at once. A file belongs to the video when the two
// share a base name (Show.S03E02.en.srt with Show.S03E02.mkv, or a season-wide Show.S03.srt) or carry the same
// episode mark (Show.3x02.srt with Show.S03E02.mkv).
func subFilesForVideo(names []string, cur string) []mpvSubFile {
	all := subFilesFrom(names)
	if cur == "" {
		return all
	}
	stem := func(n string) string {
		return strings.ToLower(strings.TrimSuffix(filepath.Base(n), filepath.Ext(n)))
	}
	curStem := stem(cur)
	curS, curE, curOK := episodeMarker(filepath.Base(cur))
	out := make([]mpvSubFile, 0, len(all))
	for _, f := range all {
		s := stem(f.Name)
		if strings.HasPrefix(s, curStem) || strings.HasPrefix(curStem, s) {
			out = append(out, f)
			continue
		}
		// A subtitle that names no episode (Show.S03.en.srt, Movie.en.srt) belongs to the video whose name it
		// starts: trailing tokens are dropped one at a time, and the drop stops before the episode mark, so
		// Show.S03E01.ar.srt can never fall through to Show.S03 and match Show.S03E02.
		if fs, fe, ok := episodeMarker(filepath.Base(f.Name)); ok {
			if curOK && fs == curS && fe == curE {
				out = append(out, f)
			}
			continue
		}
		for base := s; ; {
			if strings.HasPrefix(curStem, base) {
				out = append(out, f)
				break
			}
			i := strings.LastIndexAny(base, "._- ")
			if i <= 0 {
				break
			}
			base = base[:i]
		}
	}
	return out
}

// subSearchNote is what the panel says about the online search before it has an answer. The search runs after
// the player starts, and an empty column reads as "there is no online subtitle" instead of "still looking".
func (a *App) subSearchNote() string {
	a.mu.Lock()
	cfg := a.state.TorrentCfg
	a.mu.Unlock()
	if cfg.NoSubAuto || loadSubKeys(a.dir) == (subKeys{}) {
		return ""
	}
	return "searching"
}

// refreshSubPanelLive puts the subtitle panel on the episode the stream is on now: that episode's own rows and
// its own search. A hop used to leave the previous episode's files and results in the panel, and the results
// belong to the video they were found for.
func (a *App) refreshSubPanelLive(hash string, cur int) {
	names := a.torrentEngine().videoNames(hash)
	if cur < 0 || cur >= len(names) {
		return
	}
	file := names[cur]
	langs, files := a.playerSubExtra(hash, cur)
	gen := beginSubSearch(hash, file, findSubLang(a.subLangSetting()).Code)
	_ = writeMpvSubsFileNote(mpvPlayerDir(), langs, files, nil, a.subSearchNote())
	playerCommandFn("script-message", "sail-subs")
	go a.streamSubtitlesLiveGen(hash, file, langs, files, gen)
}

// subFiles lists the subtitle files inside the torrent: the panel's "From the torrent" row and each
// language's own row read this list.
func (e *torrentEngine) subFiles(hash string) []mpvSubFile {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		return nil
	}
	var names []string
	for _, f := range t.Files() {
		names = append(names, f.DisplayPath())
	}
	return subFilesFrom(names)
}

// subFilesFrom picks the subtitle files out of a torrent's file list. Idx is the file's place in that list,
// which is the index the stream routes take.
func subFilesFrom(names []string) []mpvSubFile {
	var out []mpvSubFile
	for i, n := range names {
		ext := strings.ToLower(filepath.Ext(n))
		if !subtitleExts[ext] {
			continue
		}
		out = append(out, mpvSubFile{Name: n, Lang: guessSubDisplay(n), Fmt: strings.ToUpper(strings.TrimPrefix(ext, ".")), Idx: i})
	}
	return out
}

// StreamTo moves a running stream to one particular video file of the same torrent. StreamNext and StreamPrev
// are this same move with the neighbour worked out first; the player's own address for a neighbour calls it
// directly. A request for the file the stream is already on is a no-op, which is what keeps the player's
// repeated requests for one address from moving anything.
func (e *torrentEngine) StreamTo(hash string, idx int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.streams[hash]
	if st == nil {
		return errors.New("not streaming")
	}
	if st.File == idx {
		return nil
	}
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		return errors.New("torrent not ready")
	}
	files := t.Files()
	if idx < 0 || idx >= len(files) {
		return errors.New("file not found")
	}
	if st.Temp && files[idx].Length() > int64(e.set.cacheGB())<<30 {
		return errors.New("That file is larger than the streaming cache size in Settings.")
	}
	if st.Temp {
		files[st.File].SetPriority(torrent.PiecePriorityNone)
	}
	files[idx].SetPriority(torrent.PiecePriorityNormal)
	st.File = idx
	return nil
}

// resetStreamProbe makes the next request for this torrent probe its file again, so a file reached by a hop is
// checked for data the same way the first one was.
func (e *torrentEngine) resetStreamProbe(hash string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if st := e.streams[hash]; st != nil {
		st.Probed = false
		st.ProbedAt = time.Time{}
		st.NoData = false
		st.Note = "Looking for peers for this file\u2026"
	}
}

// fileLength is the size of one file in a torrent, or 0 when it is not known.
func (e *torrentEngine) fileLength(hash string, idx int) int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		return 0
	}
	files := t.Files()
	if idx < 0 || idx >= len(files) {
		return 0
	}
	return files[idx].Length()
}

// StreamNext moves a running stream to the next video file of the same torrent and returns its index.
func (e *torrentEngine) StreamNext(hash string) (int, error) {
	names := e.videoNames(hash)
	e.mu.Lock()
	st := e.streams[hash]
	e.mu.Unlock()
	if st == nil || len(names) == 0 {
		return -1, errors.New("not streaming")
	}
	next := nextVideoIndex(names, st.File)
	if next < 0 {
		return -1, errors.New("no next video")
	}
	if err := e.StreamTo(hash, next); err != nil {
		return -1, err
	}
	return next, nil
}

// StreamReleased ends a stream when the player closes. A "Stream only" torrent is marked closed —
// which is what raises the Keep or Delete question — when playback started OR bytes were served OR
// data was downloaded. Gating only on the player's position report lost the question whenever that
// report was missed (pipe failure, a stall longer than the watcher's old 90 s window, a position
// under its threshold), leaving downloaded cache data with no prompt. Only a player that closed
// with literally nothing downloaded and nothing served stays unmarked, so Watch can be retried.
func (e *torrentEngine) StreamReleased(hash string, played bool) {
	e.mu.Lock()
	st := e.streams[hash]
	if st == nil {
		e.mu.Unlock()
		return
	}
	if !st.Temp {
		delete(e.streams, hash)
		e.mu.Unlock()
		return
	}
	var downloaded int64
	if t := e.find(hash); t != nil && t.Info() != nil {
		if files := t.Files(); st.File >= 0 && st.File < len(files) {
			downloaded = files[st.File].BytesCompleted()
		}
	}
	served := st.Served
	st.Closed = played || served > 0 || downloaded > 0
	closed := st.Closed
	e.mu.Unlock()
	sailLogC("PLAYER", "stream-only player closed for %s: played %v, %d bytes served, %d bytes downloaded; Keep/Delete question %v",
		hash, played, served, downloaded, closed)
}

// streamClosedPending reports whether a stream-only torrent is waiting for the Keep/Delete choice.
// The API exposes it so the window can ask even if it missed the list poll that carried the flag.
func (e *torrentEngine) streamClosedPending(hash string) (temp, closed bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if st := e.streams[hash]; st != nil {
		return st.Temp, st.Closed
	}
	return false, false
}

// noteStreamServed records bytes handed to the player for the Keep/Delete decision above.
func (e *torrentEngine) noteStreamServed(hash string, n int64) {
	if n <= 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if st := e.streams[hash]; st != nil {
		st.Served += n
		if st.Note != "" && !st.NoData {
			st.Note = ""
		}
	}
}

// StreamDelete removes a "Stream only" torrent and its cached data.
func (e *torrentEngine) StreamDelete(hash string) error {
	e.mu.Lock()
	st := e.streams[hash]
	e.mu.Unlock()
	if st == nil || !st.Temp {
		return errors.New("not a stream-only torrent")
	}
	e.RemoveFiles(hash, false) // also drops the stream and its cache folder
	return nil
}

// StreamKeep turns a "Stream only" torrent into a normal download in dir.
func (e *torrentEngine) StreamKeep(hash, dir string) error {
	e.mu.Lock()
	st := e.streams[hash]
	e.mu.Unlock()
	if st == nil || !st.Temp {
		return errors.New("not a stream-only torrent")
	}
	if err := e.Relocate(hash, dir, true); err != nil {
		return err
	}
	e.mu.Lock()
	if t := e.find(hash); t != nil {
		for _, f := range t.Files() {
			f.SetPriority(torrent.PiecePriorityNormal)
		}
	}
	delete(e.streams, hash)
	e.mu.Unlock()
	_ = e.SetSeeding(hash, true)
	_ = e.SetSequential(hash, false)
	return nil
}

func (e *torrentEngine) streamInfo(hash string) (state string, closed bool) {
	st := e.streams[hash]
	if st == nil {
		return "", false
	}
	if st.Temp {
		return "temp", st.Closed
	}
	return "watch", false
}

// streamProbeWait is how long the first request for the chosen file waits for a first byte while
// peer recovery runs, before Sail decides what to tell the player. It used to be 6 s per file and
// then silently move to the next episode: a cold swarm (trackers still answering, DHT still
// walking, no peer connected yet) delivered nothing in 6 s, so episode 1 became episode 2 without
// a word, and a pack with no answering file was declared "not being seeded" after 48 s even though
// its trackers reported hundreds of seeders. Sail now stays on the chosen file, spends the window
// on recovery, and only refuses when discovery itself found nothing alive.
const streamProbeWait = 25 * time.Second

// streamReprobeAfter is how long a "no data" answer stands before a later request may probe again.
// Peers arrive late; a dead answer cached for the whole session turned a retry into the same 503.
const streamReprobeAfter = 20 * time.Second

// nextPlayableVideo returns the next video file after idx in the torrent's own order.
func nextPlayableVideo(names []string, idx int) (int, bool) {
	for i := idx + 1; i < len(names); i++ {
		if isVideoName(names[i]) {
			return i, true
		}
	}
	return 0, false
}

// probeStreamFile reports whether file idx delivers a byte within wait. The reader is closed either way.
func (e *torrentEngine) probeStreamFile(hash string, idx int, wait time.Duration) bool {
	rd, _, err := e.streamReader(hash, idx)
	if err != nil {
		return false
	}
	ok := make(chan bool, 1)
	go func() {
		buf := make([]byte, 4096)
		n, err := io.ReadFull(rd, buf)
		ok <- n > 0 && (err == nil || err == io.ErrUnexpectedEOF || err == io.EOF)
	}()
	select {
	case v := <-ok:
		rd.Close()
		return v
	case <-time.After(wait):
		rd.Close()
		return false
	}
}

// seededCandidates lists the videos after idx in episode order. Kept for the neighbour/order logic
// and its tests; playback no longer falls back to these on its own (see nextSeededVideo).
func seededCandidates(names []string, idx int) []int {
	vids := videoOrder(names)
	var out []int
	for k, v := range vids {
		if v.i == idx {
			for _, w := range vids[k+1:] {
				out = append(out, w.i)
			}
			return out
		}
	}
	return nil
}

// pickSeededVideo probes the chosen file, then each candidate in order. Retained as a pure helper;
// the stream path deliberately does not use it to switch episodes silently.
func pickSeededVideo(idx int, candidates []int, probe func(int) bool) (int, bool) {
	if probe(idx) {
		return idx, true
	}
	for _, c := range candidates {
		if probe(c) {
			return c, true
		}
	}
	return idx, false
}

// discoveryEvidence says whether peer discovery found anything alive for this torrent — a peer in
// any state, a tracker that answered with seeders/peers, or a DHT with nodes — and a short detail
// for the log/card. "0 connected peers right now" alone is not evidence a file is unseeded.
func (e *torrentEngine) discoveryEvidence(hash string) (bool, string) {
	e.mu.Lock()
	t := e.find(hash)
	e.mu.Unlock()
	if t == nil {
		return false, "torrent not in the engine"
	}
	st := t.Stats()
	if st.ActivePeers > 0 || st.HalfOpenPeers > 0 || st.TotalPeers > 0 {
		return true, fmt.Sprintf("%d connected, %d half-open, %d known peer(s)", st.ActivePeers, st.HalfOpenPeers, st.TotalPeers)
	}
	seeds, answered := 0, 0
	trackerProbes.Lock()
	for _, u := range trackerList(t) {
		if p := trackerProbes.m[hash+" "+u]; p != nil && !p.busy && p.ok {
			answered++
			seeds += p.seeds
			if len(p.peers) > 0 {
				trackerProbes.Unlock()
				return true, fmt.Sprintf("a tracker returned %d peer(s)", len(p.peers))
			}
		}
	}
	trackerProbes.Unlock()
	if answered > 0 && seeds > 0 {
		return true, fmt.Sprintf("%d tracker(s) answered reporting %d seeder(s)", answered, seeds)
	}
	if nodes, known := e.dhtNodeCount(); known && nodes > 0 && !torrentIsPrivate(t) {
		return true, fmt.Sprintf("DHT knows %d node(s), still looking for peers", nodes)
	}
	if answered > 0 {
		return false, fmt.Sprintf("%d tracker(s) answered reporting no seeders", answered)
	}
	return false, "no tracker answered, no peers, no DHT nodes"
}

// nextSeededVideo gives the CHOSEN file its first-byte window while peer recovery runs, and stays
// on that file. It returns (idx, true) when a byte arrived, and also when none arrived yet but
// discovery is alive: the player then buffers on the chosen episode while recovery continues,
// instead of being moved to another episode or told the file is not seeded. It returns
// (idx, false) only when the window passed and discovery found nothing alive at all.
func (e *torrentEngine) nextSeededVideo(hash string, idx int, wait time.Duration) (int, bool) {
	e.mu.Lock()
	if st := e.streams[hash]; st != nil {
		st.File = idx
		st.Note = "Looking for peers for this file\u2026"
	}
	if t := e.find(hash); t != nil && t.Info() != nil {
		if files := t.Files(); idx >= 0 && idx < len(files) {
			files[idx].SetPriority(torrent.PiecePriorityNormal)
		}
	}
	e.mu.Unlock()
	// The first pieces are what playback needs; raise them while probing.
	raised := e.seekPieces(hash, idx, 0, 8)
	defer e.releasePieces(hash, raised)
	// Recovery during the wait, not after it: re-announce/DHT/known peers at the start and again
	// part-way through, throttled so overlapping requests cannot announce-storm.
	e.recoverPeersThrottled(hash, "first-byte wait", 10*time.Second)
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(8 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				e.recoverPeersThrottled(hash, "first-byte wait", 8*time.Second)
			}
		}
	}()
	got := e.probeStreamFile(hash, idx, wait)
	close(done)
	if got {
		e.mu.Lock()
		if st := e.streams[hash]; st != nil {
			st.NoData, st.Note = false, ""
		}
		e.mu.Unlock()
		return idx, true
	}
	alive, detail := e.discoveryEvidence(hash)
	e.mu.Lock()
	if st := e.streams[hash]; st != nil {
		st.File = idx
		if alive {
			st.NoData = false
			st.Note = "Waiting for a peer for this file \u2014 Sail is re-asking its trackers and the DHT. Playback will start when one connects."
		} else {
			st.NoData = true
			st.Note = "No peers found for this file yet. Sail re-asked its trackers and the DHT; try Watch again in a moment, or add trackers."
		}
	}
	e.mu.Unlock()
	sailLogC("TORRENT", "stream %s: file %d delivered nothing in %s; discovery alive %v (%s); staying on the chosen file", hash, idx, wait, alive, detail)
	if alive {
		// Keep recovery going behind the player's buffering.
		e.recoverPeersThrottled(hash, "waiting for first peer", 15*time.Second)
	}
	return idx, alive
}

// probeStreamOnce runs the first-byte window once per file (the player opens several requests for
// the same file), except that a no-data answer expires: a later request after streamReprobeAfter
// probes again, because peers may have arrived since.
func (e *torrentEngine) probeStreamOnce(hash string, idx int, wait time.Duration) (int, bool) {
	e.mu.Lock()
	st := e.streams[hash]
	if st == nil {
		e.mu.Unlock()
		return idx, true
	}
	if st.Probed && (!st.NoData || time.Since(st.ProbedAt) < streamReprobeAfter) {
		cur, dead := st.File, st.NoData
		e.mu.Unlock()
		if cur != idx {
			// Never answer a request for one episode with another episode's probe result.
			cur = idx
		}
		return cur, !dead
	}
	st.Probed, st.ProbedAt, st.NoData = true, time.Now(), false
	e.mu.Unlock()
	return e.nextSeededVideo(hash, idx, wait)
}

// streamNote is the progress/status line the watch card shows for this stream. Caller holds e.mu.
func (e *torrentEngine) streamNote(hash string) string {
	if st := e.streams[hash]; st != nil {
		if st.Note != "" {
			return st.Note
		}
		if st.NoData {
			return "No peers found for this file yet. Try Watch again in a moment, or add trackers."
		}
	}
	return ""
}

// streamReader opens the file for the local player.
// rangeStart is the byte offset a Range request begins at; 0 when the request has no usable range.
func rangeStart(r *http.Request) int64 {
	rg := r.Header.Get("Range")
	i := strings.Index(rg, "=")
	if i < 0 {
		return 0
	}
	rest := rg[i+1:]
	if j := strings.IndexAny(rest, "-,"); j > 0 {
		if v, err := strconv.ParseInt(rest[:j], 10, 64); err == nil && v > 0 {
			return v
		}
	}
	return 0
}

// seekPieces raises the pieces under a range request to now priority and returns them so they can be
// lowered again. Now priority jumps the request order, so a forward seek, a backward seek or a burst
// of them all start downloading from the new position immediately.
func (e *torrentEngine) seekPieces(hash string, idx int, offset int64, n int) []int {
	e.mu.Lock()
	t := e.find(hash)
	e.mu.Unlock()
	if t == nil || t.Info() == nil || n <= 0 {
		return nil
	}
	files := t.Files()
	if idx < 0 || idx >= len(files) {
		return nil
	}
	pl := t.Info().PieceLength
	if pl <= 0 {
		return nil
	}
	first := int((files[idx].Offset() + offset) / pl)
	last := int(t.NumPieces()) - 1
	var raised []int
	for i := first; i < first+n && i <= last; i++ {
		if i < 0 {
			continue
		}
		t.Piece(i).SetPriority(torrent.PiecePriorityNow)
		raised = append(raised, i)
	}
	return raised
}

// releasePieces lowers the pieces a range request raised back to normal, so nothing stays pinned at
// now priority after the read is done.
func (e *torrentEngine) releasePieces(hash string, pieces []int) {
	if len(pieces) == 0 {
		return
	}
	e.mu.Lock()
	t := e.find(hash)
	e.mu.Unlock()
	if t == nil || t.Info() == nil {
		return
	}
	last := int(t.NumPieces()) - 1
	for _, i := range pieces {
		if i >= 0 && i <= last {
			t.Piece(i).SetPriority(torrent.PiecePriorityNormal)
		}
	}
}

func (e *torrentEngine) streamReader(hash string, idx int) (torrent.Reader, string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		return nil, "", errors.New("torrent not ready")
	}
	files := t.Files()
	if idx < 0 || idx >= len(files) {
		return nil, "", errors.New("file not found")
	}
	r := files[idx].NewReader()
	r.SetResponsive()
	r.SetReadahead(16 << 20)
	return r, filepath.Base(files[idx].DisplayPath()), nil
}

func (a *App) subLangSetting() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state.TorrentCfg.SubLang
}

// torrentStreamNextHTTP is what the player's Next episode key opens: it moves the stream to the next video file and
// sends the player on to it.
func (a *App) torrentStreamNextHTTP(w http.ResponseWriter, r *http.Request, route string) {
	hash := strings.TrimPrefix(route, "torrent-stream-next/")
	if hash == "" || strings.Contains(hash, "/") || (r.Method != "GET" && r.Method != "HEAD") {
		http.NotFound(w, r)
		return
	}
	idx, err := a.torrentEngine().StreamNext(hash)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	a.refreshPnJSON(hash, idx)
	a.refreshSubPanelLive(hash, idx)
	go a.capturePnThumbs(hash, idx)
	http.Redirect(w, r, fmt.Sprintf("/%s/torrent-stream/%s/%d", a.token, hash, idx), http.StatusFound)
}

// torrentStreamPrevHTTP is what the player's Previous episode key opens: it moves the stream back one video file
// and sends the player on to it.
func (a *App) torrentStreamPrevHTTP(w http.ResponseWriter, r *http.Request, route string) {
	hash := strings.TrimPrefix(route, "torrent-stream-prev/")
	if hash == "" || strings.Contains(hash, "/") || (r.Method != "GET" && r.Method != "HEAD") {
		http.NotFound(w, r)
		return
	}
	idx, err := a.torrentEngine().StreamPrev(hash)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	a.refreshPnJSON(hash, idx)
	a.refreshSubPanelLive(hash, idx)
	go a.capturePnThumbs(hash, idx)
	http.Redirect(w, r, fmt.Sprintf("/%s/torrent-stream/%s/%d", a.token, hash, idx), http.StatusFound)
}

// torrentSubFileHTTP serves route "torrent-sub-file/<hash>/<file index>": a subtitle file stored inside the
// torrent, for the skin's subtitle panel. Only subtitle extensions are served.
func (a *App) torrentSubFileHTTP(w http.ResponseWriter, r *http.Request, route string) {
	parts := strings.Split(strings.TrimPrefix(route, "torrent-sub-file/"), "/")
	if len(parts) != 2 || (r.Method != "GET" && r.Method != "HEAD") {
		http.NotFound(w, r)
		return
	}
	idx, err := strconv.Atoi(parts[1])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	e := a.torrentEngine()
	e.mu.Lock()
	t := e.find(parts[0])
	e.mu.Unlock()
	if t == nil || t.Info() == nil || idx < 0 || idx >= len(t.Files()) {
		http.NotFound(w, r)
		return
	}
	f := t.Files()[idx]
	if !subtitleExts[strings.ToLower(filepath.Ext(f.DisplayPath()))] {
		http.NotFound(w, r)
		return
	}
	f.SetPriority(torrent.PiecePriorityNormal)
	rd := f.NewReader()
	defer rd.Close()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.Copy(w, rd)
}

// hopStream moves the running stream of a torrent to another video file of it. The player asks for a
// neighbour by that file's own address, so the request itself is what starts and prioritises that file: the
// download begins before the player is given a byte, and the arrows, the hover cards and the subtitle panel
// are rewritten for the episode now on screen. Only a video file of this torrent is a hop; anything else is a
// request for something this route does not serve.
func (a *App) hopStream(hash string, idx int) error {
	e := a.torrentEngine()
	names := e.videoNames(hash)
	if idx < 0 || idx >= len(names) || !isVideoName(names[idx]) {
		return errors.New("not a video file of this torrent")
	}
	if err := e.StreamTo(hash, idx); err != nil {
		return err
	}
	// The new file gets the same "does this one deliver?" check the first playback had. Without it the probe
	// answered from the state of the episode before, so a hop to a file the swarm does not seed sat at 0 KB for
	// ever with the old episode's last frame on screen, which looks exactly like "the arrow did nothing".
	e.resetStreamProbe(hash)
	e.recoverPeersThrottled(hash, "episode hop", 10*time.Second)
	sailLogC("TORRENT", "hop %s: the player asked for file %d (%s), the stream moved to it", hash, idx, filepath.Base(names[idx]))
	a.refreshPnJSON(hash, idx)
	a.refreshSubPanelLive(hash, idx)
	go a.capturePnThumbs(hash, idx)
	return nil
}

// torrentStreamHTTP serves route "torrent-stream/<hash>/<file index>" with Range support, for the local player.
func (a *App) torrentStreamHTTP(w http.ResponseWriter, r *http.Request, route string) {
	parts := strings.Split(strings.TrimPrefix(route, "torrent-stream/"), "/")
	if len(parts) != 2 || (r.Method != "GET" && r.Method != "HEAD") {
		http.NotFound(w, r)
		return
	}
	idx, err := strconv.Atoi(parts[1])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	e := a.torrentEngine()
	e.mu.Lock()
	st := e.streams[parts[0]]
	e.mu.Unlock()
	if st == nil {
		http.NotFound(w, r)
		return
	}
	if st.File != idx {
		// The player is asking for a video file this torrent is not streaming: that is the hop to the
		// neighbour, which loads that file's own address. Move the stream there before the first byte is
		// served, so the arrow's request is what starts the download and prioritises it, and let the arrows,
		// the cards and the panel follow the new episode. Asking again for the file the stream is already on
		// changes nothing, so the player's second request for the same address cannot walk the pack.
		if err := a.hopStream(parts[0], idx); err != nil {
			sailLogC("TORRENT", "stream %s: file %d is not this torrent's to play: %v", parts[0], idx, err)
			http.NotFound(w, r)
			return
		}
	}
	// A range that starts past the end of this file belongs to a different file (the player carried the offset
	// over from the episode it was on). Saying so with a Content-Range is a real answer the player can act on;
	// the reader's own "invalid range: failed to overlap" error is not, and it killed the player.
	if from := rangeStart(r); from > 0 {
		if n := e.fileLength(parts[0], idx); n > 0 && from >= n {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", n))
			http.Error(w, "range not satisfiable", http.StatusRequestedRangeNotSatisfiable)
			sailLogC("TORRENT", "stream %s: a request from %d MB is past the end of file %d (%d MB); asked the player to start over", parts[0], from>>20, idx, n>>20)
			return
		}
	}
	// First request for the chosen file: give it its first-byte window while recovery runs, and
	// stay on this episode. Sail used to move silently to the next episode after 6 s, and to call
	// a file "not being seeded" purely because no peer was connected yet. Now a refusal happens
	// only when discovery found nothing alive; otherwise the player buffers on the chosen file
	// while recovery continues behind it, with the card showing the waiting note.
	if rangeStart(r) == 0 {
		if _, ok := e.probeStreamOnce(parts[0], idx, streamProbeWait); !ok {
			sailLogC("TORRENT", "stream %s: file %d delivered nothing and discovery found nothing alive; refusing for now", parts[0], idx)
			http.Error(w, "No peers found for this file yet. Sail re-asked its trackers and the DHT; try Watch again in a moment, or add trackers.", http.StatusServiceUnavailable)
			return
		}
	} else {
		// A range request does not re-probe, but it must not resurrect a file with a fresh
		// no-data answer. An expired answer lets the range through: peers may have arrived.
		e.mu.Lock()
		dead := st != nil && st.NoData && st.File == idx && time.Since(st.ProbedAt) < streamReprobeAfter
		e.mu.Unlock()
		if dead {
			http.Error(w, "No peers found for this file yet. Try Watch again in a moment, or add trackers.", http.StatusServiceUnavailable)
			return
		}
	}
	rd, name, err := e.streamReader(parts[0], idx)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	// The player asking for these bytes is NOT playback starting: mpv requests the first byte about 170 ms after it
	// launches, before it has drawn anything, and closing the card there is what made it flash and vanish. The card
	// closes on the player's own report that time is moving (see watchPlayerPlayback).
	// Every seek opens a new range request. Raise the pieces under it to now priority before the read
	// starts, so the client re-targets the download to where the player is now instead of finishing a
	// request order built for the old position. That is what made a backward seek sit in buffering
	// and, when the queue never came round to the new position, stop altogether.
	raised := e.seekPieces(parts[0], idx, rangeStart(r), 8)
	defer e.releasePieces(parts[0], raised)
	done := make(chan struct{})
	defer close(done)
	ctxReq, cancelReq := context.WithCancel(r.Context())
	defer cancelReq()
	go func() {
		select {
		case <-ctxReq.Done():
			rd.Close()
		case <-done:
		}
	}()
	defer rd.Close()
	if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); ct != "" {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Cache-Control", "no-store")
	// One line when a request starts and one every five seconds while it runs, so the log shows where the
	// player asked to read, how long the first byte took, and whether the swarm was delivering at all.
	short := parts[0]
	if len(short) > 12 {
		short = short[:12]
	}
	from := rangeStart(r)
	began := time.Now()
	sw := &streamLogWriter{ResponseWriter: w, began: began, lastWrite: began}
	// A seek makes the player open a new range request and walk away from the old one. The old reader
	// keeps its read-ahead pinned at the old position and competes for the same peers, so the new
	// position waits behind it. Close every older request on this file that has stopped moving.
	supersedeStaleStreams(parts[0]+"/"+parts[1], sw, cancelReq, from)
	sailLogC("TORRENT", "stream %s: request from %d MB (range %q), %d piece(s) raised to now priority", short, from>>20, r.Header.Get("Range"), len(raised))
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		var last int64
		lastAt := began
		lastLog := time.Time{}
		lastPeers := -1
		stalledSince := time.Time{}
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				e.mu.Lock()
				t := e.find(parts[0])
				var st torrent.TorrentStats
				if t != nil {
					st = t.Stats()
				}
				e.mu.Unlock()
				if t != nil && st.ActivePeers > 0 {
					// Remember live peers so a drop to zero can re-dial them.
					e.knownPeersSnapshot(parts[0], t)
				}
				sent := sw.sent()
				rate := float64(sent-last) / time.Since(lastAt).Seconds() / 1024
				moved := sent != last
				last, lastAt = sent, time.Now()
				if moved {
					stalledSince = time.Time{}
				} else if stalledSince.IsZero() {
					stalledSince = time.Now()
				}
				// Mid-stream continuity: bytes stopped (or peers hit zero) while the player
				// is waiting. Re-announce, kick the DHT and re-dial known peers now, at
				// most every 20 s, instead of serving 0 KB/s for minutes.
				if !moved && time.Since(stalledSince) >= 10*time.Second {
					e.recoverPeersThrottled(parts[0], "stream stalled", 20*time.Second)
				}
				// Log on change, or every 30 s while stalled — not an identical line every
				// 5 s for the whole stall.
				if moved || st.ActivePeers != lastPeers || time.Since(lastLog) >= 30*time.Second {
					lastLog, lastPeers = time.Now(), st.ActivePeers
					sailLogC("TORRENT", "stream %s: from %d MB, %.0fs in, %d KB served (%.0f KB/s to the player), first byte %s, peers %d connected %d half-open %d total",
						short, from>>20, time.Since(began).Seconds(), sent>>10, rate, sw.firstByte(), st.ActivePeers, st.HalfOpenPeers, st.TotalPeers)
				}
			}
		}
	}()
	http.ServeContent(sw, r, name, time.Time{}, rd)
	e.noteStreamServed(parts[0], sw.sent())
	sw.mu.Lock()
	sw.finished = true
	sw.mu.Unlock()
	sailLogC("TORRENT", "stream %s: request from %d MB ended after %.1fs, %d KB served", short, from>>20, time.Since(began).Seconds(), sw.sent()>>10)
}

// streamLogWriter counts what a stream response sent and when its first byte went out.
type streamLogWriter struct {
	http.ResponseWriter
	began time.Time
	mu    sync.Mutex
	n     int64
	first time.Duration
	// lastWrite is when the last byte went to the player.
	lastWrite time.Time
	finished  bool
}

var (
	activeStreamsMu sync.Mutex
	activeStreams   = map[string][]*activeStream{}
)

type activeStream struct {
	w      *streamLogWriter
	cancel context.CancelFunc
	from   int64
}

// supersedeStaleStreams registers a new request and closes the older ones on the same file that have
// not delivered a byte for two seconds, which is what a request the player abandoned looks like.
func supersedeStaleStreams(key string, w *streamLogWriter, cancel context.CancelFunc, from int64) {
	activeStreamsMu.Lock()
	defer activeStreamsMu.Unlock()
	var keep []*activeStream
	for _, o := range activeStreams[key] {
		o.w.mu.Lock()
		idle := time.Since(o.w.lastWrite)
		fin := o.w.finished
		o.w.mu.Unlock()
		if fin {
			continue
		}
		if o.from != from && idle > 2*time.Second {
			sailLogC("TORRENT", "stream: closing the old request from %d MB, idle %.0fs, the player moved to %d MB", o.from>>20, idle.Seconds(), from>>20)
			o.cancel()
			continue
		}
		keep = append(keep, o)
	}
	keep = append(keep, &activeStream{w: w, cancel: cancel, from: from})
	if len(keep) > 8 {
		keep = keep[len(keep)-8:]
	}
	activeStreams[key] = keep
}

func (w *streamLogWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.mu.Lock()
	if w.first == 0 && n > 0 {
		w.first = time.Since(w.began)
	}
	w.n += int64(n)
	if n > 0 {
		w.lastWrite = time.Now()
	}
	w.mu.Unlock()
	return n, err
}

func (w *streamLogWriter) sent() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.n
}

func (w *streamLogWriter) firstByte() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.first == 0 {
		return "not yet"
	}
	return fmt.Sprintf("after %d ms", w.first.Milliseconds())
}

func (w *streamLogWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// mpvPath is where Sail looks for the player: mpv.exe in the Sail tools folder.
func mpvPath() string {
	if s, ok := mpvRegistryInstalled(); ok {
		return filepath.Join(mpvPackageDir(mpvRoot, s.ID), "mpv.exe")
	}
	if runtime.GOOS == "windows" {
		return toolPath("mpv.exe")
	}
	return toolPath("mpv")
}

const errMpvMissing = "mpv was not found and could not be downloaded."

// mpvEnsure installs the player when it is missing. A test replaces it.
var mpvEnsure = ensureMpv

// playerRunning is true from the moment the player actually starts on the video's bytes until it exits. The card
// page asks about it and closes itself then, so the card never stays behind on screen and never closes before the
// player has something to show.
var playerRunning atomic.Bool

// playerStartSeen remembers the streams the player has already asked this server for, so one playback closes the
// card once and a second playback of the same torrent closes the next one.
var playerStartSeen sync.Map

// playerPlayedHashes remembers, per torrent, that playback really started in this launch. The
// single global playerRunning flag is reset by every launch, so a second player (or a retry) could
// erase the first playback's evidence before its exit goroutine read it — and with it the
// Keep/Delete question for a stream-only torrent.
var playerPlayedHashes sync.Map

func playerPlayedFor(hash string) bool {
	_, ok := playerPlayedHashes.Load(hash)
	return ok
}

// notePlayerPlayback runs when the player itself reports that the video is playing (its position moving), which is
// the only evidence that something is on screen. The player's first byte request is not: mpv asks for bytes before
// it draws a frame, so the card closed while the window was still empty. why names the signal for the log.
func notePlayerPlayback(hash, why string) {
	playerPlayedHashes.Store(hash, true)
	if _, seen := playerStartSeen.LoadOrStore(hash, true); seen {
		playerRunning.Store(true)
		return
	}
	playerRunning.Store(true)
	if n := closeAuxViewsOfKind("watch"); n > 0 {
		sailLogC("PLAYER", "closed %d watch card(s): playback started (%s)", n, why)
	}
}

// startTorrentPlayer starts the player on url; the returned channel closes when the player exits. A test replaces it.
var startTorrentPlayer = func(url, title string, x playerExtra) (<-chan struct{}, error) {
	if err := mpvCheckBeforeLaunch(); err != nil {
		return nil, err
	}
	p := mpvPath()
	if _, err := os.Stat(p); err != nil {
		return nil, errors.New(errMpvMissing)
	}
	input, script, skin, wErr := writeMpvControls(mpvPlayerDir())
	if wErr != nil {
		sailLogC("PLAYER", "control files could not be written: %v", wErr)
	}
	for _, f := range []string{input, script, skin} {
		if st, e := os.Stat(f); e == nil {
			sailLogC("PLAYER", "%s: %d bytes", f, st.Size())
		} else {
			sailLogC("PLAYER", "%s: MISSING (%v)", f, e)
		}
	}
	writeMpvSubList(mpvPlayerDir(), x.SubCands, x.AutoSubs)
	// The panel's language rows are known before anything is asked of a provider (the settings are already
	// loaded), so they are in the player's subtitle file before the player starts: the rows are there from the
	// first frame, and streamSubtitlesLive rewrites the same file when the search finishes. This also covers a
	// playback opened with a subtitle file already chosen, where no search runs at all.
	if err := writeMpvSubsFileNote(mpvPlayerDir(), x.SubLangs, x.SubFiles, nil, x.SubNote); err != nil {
		sailLogC("SUBS", "the panel's first write failed: %v", err)
	}
	// The skin reads sail-pn.json once, when its script loads, so the neighbours must be in it before the player
	// starts. It used to be written only after the first stream request, so the previous/next arrows and their
	// hover cards never appeared for the first playback.
	_ = writeMpvPnFile(mpvPlayerDir(), x, url)
	// This launch gets its own command pipe: a fixed name is one slot for the whole machine, and a player left
	// open holds it, which makes the next player fail to bind and exit the instant it starts.
	newPlayerPipeName()
	// This launch's pipe, captured once: the next launch replaces the package-level name, and the playback watcher
	// below must keep listening to the player it was started for.
	pipe := currentPlayerPipeName()
	args := mpvPlayerArgs(url, title, input, script, skin, x)
	sailLogC("PLAYER", "launching: %q", append([]string{p}, args...))
	cmd := exec.Command(p, args...)
	quietProcess(cmd)
	// The player's own output is the only way to see why a flag or the skin did not take effect, so it goes to the
	// Sail log instead of nowhere.
	if lf, e := os.Create(filepath.Join(mpvPlayerDir(), "mpv-last.log")); e == nil {
		cmd.Stdout, cmd.Stderr = lf, lf
		go func() { <-time.After(30 * time.Second); _ = lf.Close() }()
	}
	if err := cmd.Start(); err != nil {
		sailLogC("PLAYER", "launch failed: %v (pipe %s)", err, currentPlayerPipeName())
		return nil, fmt.Errorf("The player could not start: %v", err)
	}
	launchedAt := time.Now()
	sailLogC("PLAYER", "launched: pid %d, pipe %s", cmd.Process.Pid, currentPlayerPipeName())
	// The card stays open until playback really starts: the player's own request for the video's bytes is what
	// closes it (see notePlayerPlayback), never the player process merely existing.
	playerRunning.Store(false)
	playerStartSeen.Delete(x.Hash)
	playerPlayedHashes.Delete(x.Hash)
	go bringPlayerToFront(cmd.Process.Pid)
	ch := make(chan struct{})
	// The card closes on the player's own word that it is playing, never on the first byte request.
	go watchPlayerPlayback(pipe, x.Hash, ch)
	go startPlayerIdleWatch(ch, 2500*time.Millisecond)
	go func() {
		err := cmd.Wait()
		played := playerRunning.Load() || playerPlayedFor(x.Hash)
		// playerRunning is cleared by whoever reads this exit below, not here: the card logic runs on
		// another goroutine and has to see the same answer the log line just wrote.
		sailLogC("PLAYER", "the player exited after %.1f s (%v), playback had started: %v", time.Since(launchedAt).Seconds(), err, played)
		close(ch)
	}()
	return ch, nil
}

var torrentPlayerAvailable = func() bool { _, err := os.Stat(mpvPath()); return err == nil }

// watchTorrent starts the stream and the player. Stream-only is checked for the player first so nothing is
// downloaded when it cannot be shown.
func (a *App) watchTorrent(hash string, idx int, temp bool, title string) error {
	return a.watchTorrentWithSub(hash, idx, temp, title, "")
}

// watchTorrentWithSub starts the player. A subtitle file the user chose goes first and the online search is skipped.
func (a *App) watchTorrentWithSub(hash string, idx int, temp bool, title, localSub string) error {
	if !torrentPlayerAvailable() {
		// First use: Sail downloads and checks mpv, then carries on.
		if err := mpvEnsure(context.Background()); err != nil {
			return err
		}
	}
	e := a.torrentEngine()
	if err := e.StreamStart(hash, idx, temp); err != nil {
		return err
	}
	url := fmt.Sprintf("http://%s/%s/torrent-stream/%s/%d", a.host, a.token, hash, idx)
	a.mu.Lock()
	style := subStyleArgs(a.state.TorrentCfg)
	a.mu.Unlock()
	// The panel's LANGUAGES column lists these names, and a language row is the only way to that language's
	// online results: with none the panel shows only Off, Embedded, Loaded and From the torrent, and an
	// online subtitle can never be picked.
	subLangs, subFiles := a.playerSubExtra(hash, idx)
	subNote := a.subSearchNote()
	// The panel lists the subtitle files inside the torrent; picking one loads it from this address (the skin
	// appends the file index). Without it the pick silently did nothing.
	x := playerExtra{Style: style, Hash: hash, SubLangs: subLangs, SubFiles: subFiles, SubNote: subNote,
		SubBase: fmt.Sprintf("http://%s/%s/torrent-sub-file/%s", a.host, a.token, hash)}
	// The arrows and their hover cards need this video's neighbours, and the skin reads them from sail-pn.json
	// when it loads. Filling them here, before the write below and before the player starts, is what puts them
	// on screen; a file written with only the address said "single" and both arrows were missing until a hop.
	a.pnOrder(&x, hash, idx)
	// The arrows and the P/N keys open the neighbour's OWN address, never torrent-stream-next. That route moves
	// the stream one file further on every request, and the player asks for the address it was given more than
	// once for a single load (the open, then the range request for the position it resumed at). So one click
	// walked the pack: file 1, file 2, file 3, file 4. Each step applied the previous file's range to a
	// different file, the third request came back 416 "invalid range: failed to overlap", the stream then served
	// 0 KB for 22 s and the player exited with nothing on screen. A file's own address always means that file.
	if x.NextDirect != "" {
		x.NextURL = x.NextDirect
	}
	if x.PrevDirect != "" {
		x.PrevURL = x.PrevDirect
	}
	watchName := ""
	subGen := int64(0)
	if localSub != "" {
		x.SubFile = localSub
	} else if names := e.videoNames(hash); idx >= 0 && idx < len(names) {
		watchName = names[idx]
		// A pack's player title is the episode's own name: the pack name says nothing about which episode is on
		// screen, and it was what the player showed.
		if len(videoOrder(names)) > 1 {
			title = strings.TrimSuffix(filepath.Base(watchName), filepath.Ext(watchName))
		}
		// A fresh session for this playback: candidates left over from an earlier episode or playback
		// must not populate this one's panel or T menu.
		subGen = beginSubSearch(hash, watchName, findSubLang(a.subLangSetting()).Code)
		if loadSubKeys(a.dir) != (subKeys{}) {
			// Keys exist: the player opens at once and the search runs in the background, then
			// the results are pushed to the running player (see streamSubtitlesLive). The U key
			// can search again later.
			x.SubURL = fmt.Sprintf("http://%s/%s/subtitle-auto/%s", a.host, a.token, hash)
		}
	}
	// The card goes on screen first. The player used to launch before the card window existed, so the card opened
	// onto a playback that had already asked for its first byte half a second earlier, and that is what made it
	// flash. The wait is capped so a card that never opens cannot hold the player back.
	if ch := currentWatchCardShown(); ch != nil {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			sailLogC("PLAYER", "the card window did not report being shown within 5 s; starting the player anyway")
		}
	}
	done, err := startTorrentPlayer(url, title, x)
	if err != nil {
		if temp {
			_ = e.StreamDelete(hash)
		}
		return err
	}
	go func() {
		<-done
		played := playerRunning.Load() || playerPlayedFor(hash)
		if played {
			playerRunning.Store(false)
			closeAuxViewsOfKind("watch")
		} else {
			sailLogC("PLAYER", "the player ended without a playback report; served/downloaded bytes still decide the Keep/Delete question")
		}
		e.StreamReleased(hash, played)
		playerPlayedHashes.Delete(hash)
		if temp {
			if _, closed := e.streamClosedPending(hash); closed {
				// The Keep or Delete question lives in the torrents view. Tell that view — via
				// its own exported refresh, not the main page's refresh() which never looked
				// at streamClosed — to show itself and re-read the list, raise the window,
				// and repeat the nudge: a dialog or tab switch at the first instant must not
				// swallow the question. askStream itself de-duplicates while it is open.
				script := "try{if(typeof tab==='function')tab('torrents')}catch(e){}try{if(window.torrentsInternals&&typeof window.torrentsInternals.refresh==='function')window.torrentsInternals.refresh()}catch(e){}"
				evalInMain(script)
				go raiseMain()
				go func() {
					for _, d := range []time.Duration{1500 * time.Millisecond, 4 * time.Second} {
						time.Sleep(d)
						if _, still := e.streamClosedPending(hash); !still {
							return
						}
						evalInMain(script)
					}
				}()
			}
		}
	}()
	// The player's loading screen takes the title's artwork, and the hover cards take frames of the videos
	// beside this one. Both run after the player is up, so neither delays playback.
	go a.preparePlayerArt(hash, idx)
	go a.capturePnThumbs(hash, idx)
	// The downloaded range on the player's seek bar follows the real download while the player lives.
	go a.streamProgressLive(hash, idx, done)
	// A stream that stops downloading writes one tagged line to the Sail log with the torrent state, the file
	// being played, the peers, the DHT and every tracker's last announce result, so a stall can be read later.
	go a.streamStallWatchdog(hash, idx, mpvPlayerDir(), done)
	if localSub == "" && watchName != "" {
		// Online subtitles search after launch: the player never waits for it. Results are written
		// next to the player controls, where the skin and the track menu pick them up live.
		go a.streamSubtitlesLiveGen(hash, watchName, x.SubLangs, x.SubFiles, subGen)
	}
	return nil
}

// streamProgressLive rewrites sail-progress.json next to the player controls about once a second with the
// completed fraction of the file being played, so the skin can draw the downloaded range on the seek bar.
func (a *App) streamProgressLive(hash string, idx int, done <-chan struct{}) {
	dir := mpvPlayerDir()
	write := func() {
		frac, ok := a.torrentEngine().streamFileProgress(hash, idx)
		if !ok {
			return
		}
		b, err := json.Marshal(map[string]any{"loaded": frac, "done": frac >= 1})
		if err != nil {
			return
		}
		tmp := filepath.Join(dir, "sail-progress.tmp")
		if os.WriteFile(tmp, b, 0o600) == nil {
			_ = os.Rename(tmp, filepath.Join(dir, "sail-progress.json"))
		}
	}
	write()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-done:
			write()
			return
		case <-tick.C:
			write()
		}
	}
}

// pnThumbMu keeps sail-pn.json rewrites whole when a hop and the background hover-card frame capture
// update it at the same time.
var pnThumbMu sync.Mutex

// refreshPnJSON rewrites sail-pn.json for the video the stream is on now, so the player's arrows and its
// position memory follow every hop between episodes.
func (a *App) refreshPnJSON(hash string, cur int) {
	x := playerExtra{}
	a.pnOrder(&x, hash, cur)
	// The title's own artwork, once it has been fetched for this player session; a hop keeps it.
	x.ArtBG, x.ArtLogo = a.playerArtCached(hash)
	pnThumbMu.Lock()
	err := writeMpvPnFile(mpvPlayerDir(), x, fmt.Sprintf("http://%s/%s/torrent-stream/%s/%d", a.host, a.token, hash, cur))
	pnThumbMu.Unlock()
	if err != nil {
		return
	}
	// The skin takes the file once when it loads, so a rewrite after that (a hop, the artwork, the hover-card
	// frames) is only seen when the player is told to read it again.
	playerCommandFn("script-message", "sail-pn")
}

// pnOrder fills x with the torrent's episode order and this video's own neighbours. The launch-time write and
// every later rewrite run this same computation, so the arrows cannot be missing from one and present in the
// other. NextURL is left alone when the caller already set it: the legacy controls script loads that address.
func (a *App) pnOrder(x *playerExtra, hash string, cur int) {
	vids := videoOrder(a.torrentEngine().videoNames(hash))
	x.VidCount = len(vids)
	for k, v := range vids {
		if v.i != cur {
			continue
		}
		if k+1 < len(vids) {
			if x.NextURL == "" {
				x.NextURL = "yes"
			}
			x.NextName = vids[k+1].n
			x.NextPos = k + 2
			x.NextDirect = fmt.Sprintf("http://%s/%s/torrent-stream/%s/%d", a.host, a.token, hash, vids[k+1].i)
			x.NextThumb = a.siblingThumb(hash, vids[k+1].i)
			x.NextEp = episodeLabel(vids[k+1].n)
			x.NextTitle, x.NextPlot = a.cardMeta(hash, vids[k+1].n, x.NextEp)
		}
		if k > 0 {
			x.PrevURL = "yes"
			x.PrevName = vids[k-1].n
			x.PrevPos = k
			x.PrevDirect = fmt.Sprintf("http://%s/%s/torrent-stream/%s/%d", a.host, a.token, hash, vids[k-1].i)
			x.PrevThumb = a.siblingThumb(hash, vids[k-1].i)
			x.PrevEp = episodeLabel(vids[k-1].n)
			x.PrevTitle, x.PrevPlot = a.cardMeta(hash, vids[k-1].n, x.PrevEp)
		}
		break
	}
}

// siblingVideoOnDisk is the path of one video file of a torrent when that file is already complete on this
// disk, and "" when it is not (nothing downloaded yet, a bad index, or no engine at all). The path is built
// from the engine's own folder and the file's own name inside the torrent, never from anything else.
func (a *App) siblingVideoOnDisk(hash string, file int) string {
	a.torrentMu.Lock()
	e := a.torrents
	a.torrentMu.Unlock()
	if e == nil || file < 0 {
		return ""
	}
	e.mu.Lock()
	t := e.find(hash)
	dir := e.dir
	e.mu.Unlock()
	if t == nil || dir == "" {
		return ""
	}
	files := t.Files()
	if file >= len(files) {
		return ""
	}
	f := files[file]
	if f.Length() <= 0 || f.BytesCompleted() < f.Length() {
		return ""
	}
	name := f.Path()
	if name == "" {
		return ""
	}
	return filepath.Join(dir, filepath.FromSlash(name))
}

func (e *torrentEngine) StreamPrev(hash string) (int, error) {
	names := e.videoNames(hash)
	e.mu.Lock()
	st := e.streams[hash]
	e.mu.Unlock()
	if st == nil || len(names) == 0 {
		return -1, errors.New("not streaming")
	}
	prev := prevVideoIndex(names, st.File)
	if prev < 0 {
		return -1, errors.New("no previous video")
	}
	if err := e.StreamTo(hash, prev); err != nil {
		return -1, err
	}
	return prev, nil
}
