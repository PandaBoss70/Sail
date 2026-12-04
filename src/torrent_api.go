package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// raiseMain brings the main window to the front; a test replaces it.
var raiseMain = raiseMainWindow

// openTorrentAddWindow opens the Add torrent window (its own window, like Review download). It reports false when
// there is no separate window to open (neither the Windows desktop app nor the macOS host app); a test replaces it.
var openTorrentAddWindow = func(a *App, id string) bool {
	if !a.desktop || (runtime.GOOS != "windows" && !macHost()) {
		return false
	}
	return a.openAuxWindow("torrentadd", id) == nil
}

// queueTorrentAdd keeps a magnet link or .torrent file for the Add window and opens it. When no separate window can
// be opened the item goes to the main window's inbox instead (and the main window is raised).
func (a *App) queueTorrentAdd(magnet, b64 string, mainWindowToo bool) bool {
	id := randomID(8)
	a.torrentMu.Lock()
	if a.torrentPending == nil {
		a.torrentPending = map[string]torrentPendingItem{}
	}
	for k, v := range a.torrentPending {
		if time.Since(v.At) > 30*time.Minute {
			delete(a.torrentPending, k)
		}
	}
	if len(a.torrentPending) >= 20 {
		a.torrentMu.Unlock()
		return false
	}
	a.torrentPending[id] = torrentPendingItem{Magnet: magnet, TorrentB64: b64, At: time.Now()}
	a.torrentMu.Unlock()
	if openTorrentAddWindow(a, id) {
		return true
	}
	a.torrentMu.Lock()
	delete(a.torrentPending, id)
	if mainWindowToo && len(a.torrentInbox) < 20 {
		a.torrentInbox = append(a.torrentInbox, torrentInboxItem{Magnet: magnet, TorrentB64: b64})
	}
	a.torrentMu.Unlock()
	if mainWindowToo {
		go raiseMain()
	}
	return false
}

// rememberTorrentFolder records the folder in the same recent-folders list the Review download window uses.
func (a *App) rememberTorrentFolder(dir string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	oldRecent, oldLast := a.state.RecentFolders, a.state.LastDownloadFolder
	a.state.LastDownloadFolder = dir
	a.state.RecentFolders = recentFoldersWith(a.state.RecentFolders, dir)
	if a.save() != nil {
		a.state.RecentFolders, a.state.LastDownloadFolder = oldRecent, oldLast
	}
}

// torrentRoute serves POST /api/torrents. The engine starts only when a torrent is added.
func (a *App) torrentRoute(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Action, Magnet, TorrentB64, Hash, Dir string
		Delete, DeleteTorrent                 bool
		Trackers                              []string
		Name, How                             string
		Down, Up                              int64
		On                                    bool
		Move                                  bool
		Sub, Paused, Seq, Keep                bool
		Cat                                   string
		Force, Temp                           bool
		Service, Key                          string
		SubName, SubB64                       string
		File                                  int
		At                                    int64
		Files                                 []torrentFileInfo
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	if json.NewDecoder(r.Body).Decode(&q) != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	e := a.torrentEngine()
	if q.Hash != "" && q.Action != "remove" && q.Action != "export" && q.Action != "open-folder" {
		// macOS: while files already in the folder are checked, or after they did not match, only Remove is possible.
		if err := e.Blocked(q.Hash); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
	}
	switch q.Action {
	case "fonts":
		jsonOut(w, map[string]interface{}{"fonts": installedFonts(), "default": defaultSubFont})
	case "player-status":
		// True when mpv is already installed, so the page only warns about the one-time download when it is needed.
		// macOS 13-14 without Homebrew's mpv: blocked says why the player cannot start here (never sent elsewhere).
		out := map[string]interface{}{"installed": torrentPlayerAvailable()}
		if b := mpvMacBlocked(); b != "" {
			out["blocked"] = b
		}
		jsonOut(w, out)
	case "sub-keys":
		k := loadSubKeys(a.dir)
		out := map[string]bool{}
		for _, sv := range subServices {
			out[sv] = k.get(sv) != ""
		}
		jsonOut(w, map[string]interface{}{"saved": out})
	case "sub-key-check":
		key := strings.TrimSpace(q.Key)
		if !subKeyPattern.MatchString(key) || !validSubService(q.Service) {
			http.Error(w, "That does not look like a key. Copy it again from the service.", 400)
			return
		}
		jsonOut(w, map[string]string{"result": checkSubKey(r.Context(), q.Service, key)})
	case "sub-key-set":
		// An empty key removes it. The key is stored sealed and is never sent back to the page.
		key := strings.TrimSpace(q.Key)
		if key != "" && !subKeyPattern.MatchString(key) {
			http.Error(w, "That does not look like a key. Copy it again from the service.", 400)
			return
		}
		k := loadSubKeys(a.dir)
		if !k.set(q.Service, key) {
			http.Error(w, "Unknown subtitle service", 400)
			return
		}
		if err := saveSubKeys(a.dir, k); err != nil {
			http.Error(w, "The key could not be saved.", 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "handoff":
		// From the browser extension: a magnet link or a .torrent file waits here until the window picks it up.
		a.mu.Lock()
		off := a.state.NoTorrentCapture
		a.mu.Unlock()
		if off {
			http.Error(w, "Opening torrent links in Sail is turned off", 403)
			return
		}
		m := strings.TrimSpace(q.Magnet)
		if m != "" && (!strings.HasPrefix(strings.ToLower(m), "magnet:?") || len(m) > 8192) {
			http.Error(w, "Not a magnet link", 400)
			return
		}
		if m == "" && (q.TorrentB64 == "" || len(q.TorrentB64) > 14<<20) {
			http.Error(w, "Nothing to add", 400)
			return
		}
		// The Add torrent window opens by itself on top of the browser; without a separate window the main window is raised.
		a.queueTorrentAdd(m, q.TorrentB64, true)
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "open-link":
		// From a second Sail started by Windows with a magnet link or .torrent file. The user chose this in Settings, so
		// it does not depend on the browser capture switch.
		m := strings.TrimSpace(q.Magnet)
		if m != "" && (!strings.HasPrefix(strings.ToLower(m), "magnet:?") || len(m) > 8192) {
			http.Error(w, "Not a magnet link", 400)
			return
		}
		if m == "" && (q.TorrentB64 == "" || len(q.TorrentB64) > 14<<20) {
			http.Error(w, "Nothing to add", 400)
			return
		}
		a.queueTorrentAdd(m, q.TorrentB64, true)
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "assoc-get":
		jsonOut(w, a.assocView())
		return
	case "assoc-set":
		if err := a.assocSet(q.On); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, a.assocView())
		return
	case "watch":
		// Watch now (a saved download) or Stream only (Temp, not saved): File is the index of the video file.
		if q.File < 0 {
			http.Error(w, "file not found", 400)
			return
		}
		subPath := ""
		if q.SubB64 != "" {
			p, err := a.saveLocalSubtitle(q.Hash, q.SubName, q.SubB64)
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			subPath = p
		}
		if err := a.watchTorrentWithSub(q.Hash, q.File, q.Temp, q.Name, subPath); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "stream-delete":
		if err := e.StreamDelete(q.Hash); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "stream-keep":
		dir := strings.TrimSpace(q.Dir)
		if !filepath.IsAbs(dir) {
			a.mu.Lock()
			dir = a.nextDownloadFolder()
			a.mu.Unlock()
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			http.Error(w, "Cannot use this folder", 400)
			return
		}
		if err := e.StreamKeep(q.Hash, dir); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		a.rememberTorrentFolder(dir)
		jsonOut(w, map[string]bool{"ok": true})
	case "add-window":
		// From the main window (drop, paste, Add torrent): the same separate Add window as a browser hand-off.
		m := strings.TrimSpace(q.Magnet)
		if (m == "" && q.TorrentB64 == "") || (m != "" && (!strings.HasPrefix(strings.ToLower(m), "magnet:?") || len(m) > 8192)) || len(q.TorrentB64) > 14<<20 {
			http.Error(w, "Nothing to add", 400)
			return
		}
		jsonOut(w, map[string]bool{"window": a.queueTorrentAdd(m, q.TorrentB64, false)})
		return
	case "pending":
		a.torrentMu.Lock()
		it, ok := a.torrentPending[q.Name]
		a.torrentMu.Unlock()
		if !ok {
			http.Error(w, "This Add window is no longer valid", 404)
			return
		}
		jsonOut(w, map[string]string{"Magnet": it.Magnet, "TorrentB64": it.TorrentB64})
		return
	case "inbox":
		a.torrentMu.Lock()
		items := a.torrentInbox
		a.torrentInbox = nil
		a.torrentMu.Unlock()
		if items == nil {
			items = []torrentInboxItem{}
		}
		jsonOut(w, map[string]interface{}{"items": items})
		return
	case "list":
		jsonOut(w, map[string]any{"torrents": e.List()})
	case "inspect":
		var data []byte
		if q.Magnet != "" && !strings.HasPrefix(strings.ToLower(q.Magnet), "magnet:?") {
			http.Error(w, "Not a magnet link", 400)
			return
		}
		if q.Magnet == "" {
			var err error
			if data, err = base64.StdEncoding.DecodeString(q.TorrentB64); err != nil {
				http.Error(w, "Invalid torrent file", 400)
				return
			}
		}
		info, err := e.Inspect(q.Magnet, data)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		a.mu.Lock()
		info.Dir = a.nextDownloadFolder()
		a.mu.Unlock()
		jsonOut(w, info)
	case "add-check":
		// macOS only (the page asks before it closes the Add window): can the chosen files be saved in the chosen
		// folder without taking a name that is already used there? Elsewhere the answer is always yes.
		skip := map[int]bool{}
		for i, f := range q.Files {
			skip[i] = f.Priority == "skip"
		}
		dir := strings.TrimSpace(q.Dir)
		if dir == "" {
			dir = a.state.Folder
		}
		if !filepath.IsAbs(dir) {
			http.Error(w, "Choose a full folder path", 400)
			return
		}
		if q.Sub && len(q.Files) == 1 {
			if n := safeFolderName(q.Name); n != "" {
				dir = filepath.Join(dir, n)
			}
		}
		if err := e.NamesFree(q.Hash, dir, skip); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "add-confirm":
		skip := map[int]bool{}
		for i, f := range q.Files {
			skip[i] = f.Priority == "skip"
		}
		var need int64
		for _, f := range q.Files {
			if f.Priority != "skip" {
				need += f.Size
			}
		}
		dir := strings.TrimSpace(q.Dir)
		if dir == "" {
			dir = a.state.Folder
		}
		if !filepath.IsAbs(dir) {
			http.Error(w, "Choose a full folder path", 400)
			return
		}
		if q.Sub && len(q.Files) == 1 {
			// A single file gets its own folder when asked; several files already sit in the torrent's own folder.
			if n := safeFolderName(q.Name); n != "" {
				dir = filepath.Join(dir, n)
			}
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			http.Error(w, "Cannot use this folder", 400)
			return
		}
		if ensureDynamicSpace(dir, uint64(need)+uint64(need/50)+(16<<20)) != nil {
			http.Error(w, "Not enough free disk space for this torrent", 400)
			return
		}
		// The rest runs once the torrent has started: at once, or on macOS after files already in the folder were
		// checked (StartPlaced).
		after := func() {
			if q.Keep {
				// The .torrent file is saved next to the download, never over an existing file.
				if b, n, err := e.Export(q.Hash); err == nil {
					if fn := safeFolderName(n); fn != "" {
						p := uniquePath(filepath.Join(dir, fn+".torrent"))
						if os.WriteFile(p, b, 0o644) == nil {
							e.SetTorrentFile(q.Hash, p)
						}
					}
				}
			}
			if q.Seq {
				_ = e.SetSequential(q.Hash, true)
			}
			if c := strings.TrimSpace(q.Cat); c != "" && len(c) <= 64 {
				_ = e.SetCategory(q.Hash, c)
			}
			if q.Down > 0 || q.Up > 0 {
				_ = e.SetLimits(q.Hash, q.Down, q.Up)
			}
			if q.Paused {
				e.SetPaused(q.Hash, true)
			} else if q.Force && q.At == 0 {
				e.ForceStart(q.Hash)
			} else if q.At > 0 {
				// Scheduled start: the torrent waits paused and starts at the chosen time while Sail is open.
				if wait := time.Until(time.Unix(q.At, 0)); wait > 0 && wait < 366*24*time.Hour {
					e.SetPaused(q.Hash, true)
					e.ScheduleStart(q.Hash, wait)
				}
			}
		}
		if err := e.StartPlaced(q.Hash, skip, dir, func() {
			a.rememberTorrentFolder(strings.TrimSpace(q.Dir))
			after()
		}); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "stop", "start":
		e.SetPaused(q.Hash, q.Action == "stop")
		jsonOut(w, map[string]bool{"ok": true})
	case "force-stop":
		e.ForceStop(q.Hash)
		jsonOut(w, map[string]bool{"ok": true})
	case "force-start":
		e.ForceStart(q.Hash)
		jsonOut(w, map[string]bool{"ok": true})
	case "seeding-on", "seeding-off":
		if err := e.SetSeeding(q.Hash, q.Action == "seeding-on"); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "open-folder":
		if err := openFolder(e.DirOf(q.Hash)); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "export":
		b, name, err := e.Export(q.Hash)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]string{"name": name, "torrentB64": base64.StdEncoding.EncodeToString(b)})
	case "set-trackers":
		if err := e.SetTrackers(q.Hash, q.Trackers); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "add-trackers":
		if err := e.AddTrackers(q.Hash, q.Trackers); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "move":
		if err := e.MoveInQueue(q.Hash, q.How); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "rename":
		if err := e.Rename(q.Hash, q.Name); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "limits":
		if err := e.SetLimits(q.Hash, q.Down, q.Up); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "sequential":
		if err := e.SetSequential(q.Hash, q.On); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "category":
		if err := e.SetCategory(q.Hash, q.Name); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "reannounce":
		if err := e.Relocate(q.Hash, "", false); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "set-location":
		dir := strings.TrimSpace(q.Dir)
		if !filepath.IsAbs(dir) {
			http.Error(w, "Choose a full folder path", 400)
			return
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			http.Error(w, "Cannot use this folder", 400)
			return
		}
		if err := e.Relocate(q.Hash, dir, true); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		a.rememberTorrentFolder(dir)
		jsonOut(w, map[string]bool{"ok": true})
	case "recheck":
		if err := e.Recheck(q.Hash); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "remove":
		e.RemoveWith(q.Hash, q.Delete, q.DeleteTorrent)
		jsonOut(w, map[string]bool{"ok": true})
	default:
		http.Error(w, "Unknown action", 400)
	}
}

func (a *App) torrentEngine() *torrentEngine {
	a.torrentMu.Lock()
	defer a.torrentMu.Unlock()
	if a.torrents == nil {
		a.torrents = &torrentEngine{dir: a.state.Folder, stateDir: a.dir, set: a.state.TorrentCfg.clean()}
		dir := a.dir
		a.torrents.listURL = func() string { a.mu.Lock(); defer a.mu.Unlock(); return a.state.TrackerListURL }
		a.torrents.onDone = func(name string) {
			showMainBalloon("Sail", strings.Replace(nativeText(dir, "Torrent finished: {name}"), "{name}", name, 1))
		}
	}
	return a.torrents
}

type torrentInboxItem struct {
	Magnet     string `json:"Magnet,omitempty"`
	TorrentB64 string `json:"TorrentB64,omitempty"`
}

type torrentPendingItem struct {
	Magnet     string
	TorrentB64 string
	At         time.Time
}
