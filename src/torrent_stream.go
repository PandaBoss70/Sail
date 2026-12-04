package main

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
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
	dir := e.dirs[hash]
	e.mu.Unlock()
	if st == nil || !st.Temp {
		return errors.New("not a stream-only torrent")
	}
	e.RemoveFiles(hash, false) // also drops the stream and its cache folder
	if torrentNoReplace && e.inStreamRoot(dir) {
		streamCacheGone(dir)
	}
	return nil
}

// streamCacheGone (macOS) removes a Stream only cache folder again for a moment if something is left in it. Just after
// Drop the library can still finish a file (name.part renamed to name) while the folder is being removed, which leaves
// that file behind. It runs without e.mu; dir was checked to be inside the stream cache.
func streamCacheGone(dir string) {
	for i := 0; i < 25; i++ {
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			return
		}
		time.Sleep(20 * time.Millisecond)
		_ = os.RemoveAll(dir)
	}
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
	http.Redirect(w, r, fmt.Sprintf("/%s/torrent-stream/%s/%d", a.token, hash, idx), http.StatusFound)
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
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-r.Context().Done():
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
	http.ServeContent(w, r, name, time.Time{}, rd)
}

// mpvPath is where Sail looks for the player: mpv.exe in the Sail tools folder.
func mpvPath() string {
	if s, ok := mpvRegistryInstalled(); ok {
		return filepath.Join(mpvPackageDir(mpvRoot, s.ID), "mpv.exe")
	}
	if macMpvActive() {
		if p, ok, _ := mpvMacPlayerPath(); ok {
			return p
		}
	}
	if runtime.GOOS == "windows" {
		return toolPath("mpv.exe")
	}
	return toolPath("mpv")
}

const errMpvMissing = "mpv was not found and could not be downloaded."

// mpvEnsure installs the player when it is missing. A test replaces it.
var mpvEnsure = ensureMpv

// startTorrentPlayer starts the player on url; the returned channel closes when the player exits. A test replaces it.
var startTorrentPlayer = func(url, title string, x playerExtra) (<-chan struct{}, error) {
	if err := mpvCheckBeforeLaunch(); err != nil {
		return nil, err
	}
	p := mpvPath()
	if _, err := os.Stat(p); err != nil {
		return nil, errors.New(errMpvMissing)
	}
	input, script, _ := writeMpvControls(mpvPlayerDir())
	writeMpvSubList(mpvPlayerDir(), x.SubCands, x.AutoSubs)
	cmd := exec.Command(p, mpvPlayerArgs(url, title, input, script, x)...)
	quietProcess(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("The player could not start: %v", err)
	}
	go bringPlayerToFront(cmd.Process.Pid)
	ch := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ch) }()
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
	x := playerExtra{NextURL: nextURL, Style: style}
	if localSub != "" {
		x.SubFile = localSub
	} else if names := e.videoNames(hash); idx >= 0 && idx < len(names) {
		subs, n, note := a.autoSubtitles(hash, names[idx])
		x.SubNote = note
		x.AutoSubs = subs
		if n > 0 {
			x.SubURL = fmt.Sprintf("http://%s/%s/subtitle-auto/%s", a.host, a.token, hash)
			x.SubStart = len(subs)
		} else if loadSubKeys(a.dir) != (subKeys{}) {
			// Keys exist but nothing was found yet: the U key can still search again later.
			if getSubSession(hash) == nil {
				setSubSession(hash, &subSession{File: names[idx], Lang: findSubLang(a.subLangSetting()).Code})
			}
			x.SubURL = fmt.Sprintf("http://%s/%s/subtitle-auto/%s", a.host, a.token, hash)
		}
		if ss := getSubSession(hash); ss != nil {
			x.SubCands = ss.Cands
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
		e.StreamReleased(hash)
		if temp {
			go raiseMain() // the window shows the Keep or Delete question
		}
	}()
	return nil
}
