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
	File   int
	Temp   bool
	Closed bool // the player has closed; the user has to choose Keep or Delete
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
	e.streams[hash] = &torrentStreamState{File: idx, Temp: temp}
	e.mu.Unlock()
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
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		return -1, errors.New("torrent not ready")
	}
	files := t.Files()
	if st.Temp {
		if files[next].Length() > int64(e.set.cacheGB())<<30 {
			return -1, errors.New("The next file is larger than the streaming cache size in Settings.")
		}
		files[st.File].SetPriority(torrent.PiecePriorityNone)
	}
	files[next].SetPriority(torrent.PiecePriorityNormal)
	st.File = next
	return next, nil
}

// StreamReleased is called when the player has closed.
func (e *torrentEngine) StreamReleased(hash string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if st := e.streams[hash]; st != nil {
		if st.Temp {
			st.Closed = true
		} else {
			delete(e.streams, hash)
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
	if st == nil || st.File != idx {
		http.NotFound(w, r)
		return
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
				sent := sw.sent()
				rate := float64(sent-last) / time.Since(lastAt).Seconds() / 1024
				last, lastAt = sent, time.Now()
				sailLogC("TORRENT", "stream %s: from %d MB, %.0fs in, %d KB served (%.0f KB/s to the player), first byte %s, peers %d connected %d half-open %d total",
					short, from>>20, time.Since(began).Seconds(), sent>>10, rate, sw.firstByte(), st.ActivePeers, st.HalfOpenPeers, st.TotalPeers)
			}
		}
	}()
	http.ServeContent(sw, r, name, time.Time{}, rd)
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

// notePlayerPlayback runs when the player itself reports that the video is playing (its position moving), which is
// the only evidence that something is on screen. The player's first byte request is not: mpv asks for bytes before
// it draws a frame, so the card closed while the window was still empty. why names the signal for the log.
func notePlayerPlayback(hash, why string) {
	if _, seen := playerStartSeen.LoadOrStore(hash, true); seen {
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
	playerStartSeen.Range(func(k, _ any) bool { playerStartSeen.Delete(k); return true })
	go bringPlayerToFront(cmd.Process.Pid)
	ch := make(chan struct{})
	// The card closes on the player's own word that it is playing, never on the first byte request.
	go watchPlayerPlayback(pipe, x.Hash, ch)
	go startPlayerIdleWatch(ch, 2500*time.Millisecond)
	go func() {
		err := cmd.Wait()
		played := playerRunning.Load()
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
	nextURL := ""
	if nextVideoIndex(e.videoNames(hash), idx) >= 0 {
		nextURL = fmt.Sprintf("http://%s/%s/torrent-stream-next/%s", a.host, a.token, hash)
	}
	a.mu.Lock()
	style := subStyleArgs(a.state.TorrentCfg)
	a.mu.Unlock()
	x := playerExtra{NextURL: nextURL, Style: style, Hash: hash}
	watchName := ""
	if localSub != "" {
		x.SubFile = localSub
	} else if names := e.videoNames(hash); idx >= 0 && idx < len(names) {
		watchName = names[idx]
		if loadSubKeys(a.dir) != (subKeys{}) {
			// Keys exist: the player opens at once and the search runs in the background, then
			// the results are pushed to the running player (see streamSubtitlesLive). The U key
			// can search again later.
			if getSubSession(hash) == nil {
				setSubSession(hash, &subSession{File: watchName, Lang: findSubLang(a.subLangSetting()).Code})
			}
			x.SubURL = fmt.Sprintf("http://%s/%s/subtitle-auto/%s", a.host, a.token, hash)
		}
		if ss := getSubSession(hash); ss != nil {
			x.SubCands = ss.Cands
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
		// The card belongs to a playback that started. A player that ended before it ever read a byte never
		// showed anything, so the card stays up with its own message instead of flashing away with no trace.
		if played := playerRunning.Load(); played {
			playerRunning.Store(false)
			closeAuxViewsOfKind("watch")
		} else {
			sailLogC("PLAYER", "the player ended before playback started; the card was left open")
		}
		e.StreamReleased(hash)
		if temp {
			// The Keep or Delete question lives in the main window's torrents view, so the page is told to show
			// that view and to refresh, and the window is raised: the question must be in front of him, not
			// waiting behind the window for him to find the right tab.
			evalInMain("try{if(typeof tab==='function')tab('torrents')}catch(e){}try{if(typeof refresh==='function')refresh()}catch(e){}")
			go raiseMain()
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
		go a.streamSubtitlesLive(hash, watchName, x.SubLangs, x.SubFiles)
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
	e := a.torrentEngine()
	names := e.videoNames(hash)
	vids := videoOrder(names)
	x := playerExtra{VidCount: len(vids)}
	for k, v := range vids {
		if v.i != cur {
			continue
		}
		if k+1 < len(vids) {
			x.NextURL = "yes"
			x.NextName = vids[k+1].n
			x.NextPos = k + 2
			x.NextDirect = fmt.Sprintf("http://%s/%s/torrent-stream/%s/%d", a.host, a.token, hash, vids[k+1].i)
			x.NextThumb = a.siblingThumb(hash, vids[k+1].i)
			x.NextEp = episodeLabel(vids[k+1].n)
			_, x.NextPlot = a.metaEpisodeFields(hash, vids[k+1].n)
		}
		if k > 0 {
			x.PrevURL = "yes"
			x.PrevName = vids[k-1].n
			x.PrevPos = k
			x.PrevDirect = fmt.Sprintf("http://%s/%s/torrent-stream/%s/%d", a.host, a.token, hash, vids[k-1].i)
			x.PrevThumb = a.siblingThumb(hash, vids[k-1].i)
			x.PrevEp = episodeLabel(vids[k-1].n)
			_, x.PrevPlot = a.metaEpisodeFields(hash, vids[k-1].n)
		}
		break
	}
	// The title's own artwork, once it has been fetched for this player session; a hop keeps it.
	x.ArtBG, x.ArtLogo = a.playerArtCached(hash)
	pnThumbMu.Lock()
	defer pnThumbMu.Unlock()
	_ = writeMpvPnFile(mpvPlayerDir(), x, fmt.Sprintf("http://%s/%s/torrent-stream/%s/%d", a.host, a.token, hash, cur))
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
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		return -1, errors.New("torrent not ready")
	}
	files := t.Files()
	if st.Temp {
		if files[prev].Length() > int64(e.set.cacheGB())<<30 {
			return -1, errors.New("The previous file is larger than the streaming cache size in Settings.")
		}
		files[st.File].SetPriority(torrent.PiecePriorityNone)
	}
	files[prev].SetPriority(torrent.PiecePriorityNormal)
	st.File = prev
	return prev, nil
}
