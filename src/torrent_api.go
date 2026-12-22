package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// raiseMain brings the main window to the front; a test replaces it.
var raiseMain = raiseMainWindow

// openTorrentAddWindow opens the Add torrent window (its own window, like Review download). It reports false when
// there is no separate window to open (not the Windows desktop app); a test replaces it.
var openTorrentAddWindow = func(a *App, id string) bool {
	if !a.desktop || runtime.GOOS != "windows" {
		return false
	}
	return a.openAuxWindow("torrentadd", id) == nil
}

// queueTorrentAdd keeps a magnet link or .torrent file for the Add window and opens it. When no separate window can
// be opened the item goes to the main window's inbox instead (and the main window is raised). opened reports the
// separate window; kept reports that the item is waiting somewhere the user will see it, which is what a browser
// hand-off must know before it tells the extension the link was taken.
func (a *App) queueTorrentAdd(magnet, b64 string, mainWindowToo bool) (opened, kept bool) {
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
	// A window that never came back must not block the next link: the oldest waiting items are dropped instead of
	// refusing this one, because a refused hand-off is invisible to the browser and the user sees nothing happen.
	var dropped []string
	for len(a.torrentPending) >= 20 {
		oldest, oldestAt := "", time.Time{}
		for k, v := range a.torrentPending {
			if oldest == "" || v.At.Before(oldestAt) {
				oldest, oldestAt = k, v.At
			}
		}
		delete(a.torrentPending, oldest)
		dropped = append(dropped, oldest)
	}
	a.torrentPending[id] = torrentPendingItem{Magnet: magnet, TorrentB64: b64, At: time.Now()}
	a.torrentMu.Unlock()
	for _, k := range dropped {
		sailLogC("TORRENT", "torrent handoff: dropped waiting item %s to make room; it was never opened", k)
	}
	if openTorrentAddWindow(a, id) {
		return true, true
	}
	a.torrentMu.Lock()
	delete(a.torrentPending, id)
	if mainWindowToo && len(a.torrentInbox) < 20 {
		a.torrentInbox = append(a.torrentInbox, torrentInboxItem{Magnet: magnet, TorrentB64: b64})
		kept = true
	}
	a.torrentMu.Unlock()
	if mainWindowToo {
		go raiseMain()
	}
	return false, kept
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

// humanBytes writes a size the way the window shows it, so a refusal can name real numbers.
func humanBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n >= 1<<30:
		return strconv.FormatFloat(float64(n)/(1<<30), 'f', 1, 64) + " GB"
	case n >= 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
	case n >= 1<<10:
		return strconv.FormatFloat(float64(n)/(1<<10), 'f', 0, 64) + " KB"
	}
	return strconv.FormatInt(n, 10) + " bytes"
}

// spaceRefusalMessage says how much room the add needs and how much the folder has. A refusal with only "not enough
// space" is not something a person can act on.
func spaceRefusalMessage(dir string, need int64, err error) string {
	free, ferr := freeDynamicSpace(dir)
	if ferr != nil {
		return "Not enough free space in " + dir + " for the files you kept (" + humanBytes(need) + " needed). Free some space or choose another folder."
	}
	return "Not enough free space in " + dir + ": the files you kept need " + humanBytes(need) + " and the folder has " + humanBytes(int64(free)) + " free. Free some space or choose another folder."
}

// torrentStartMessage turns an engine refusal into a sentence a person can act on. The Add window shows it and stays
// open, so a torrent that cannot start never closes on silence with nothing in the list.
func torrentStartMessage(err error) string {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	switch {
	case strings.Contains(msg, "torrent not ready"):
		return "The torrent is not ready yet. Add it again."
	case strings.Contains(msg, "no save folder"):
		return "Choose a download folder before starting the torrent."
	case strings.Contains(msg, "Not enough free"):
		return "There is not enough free space in that folder for this torrent. Choose another folder."
	case msg == "":
		return "The torrent could not start."
	default:
		return "The torrent could not start: " + msg
	}
}

// torrentRoute serves POST /api/torrents. The engine starts only when a torrent is added.
func (a *App) torrentRoute(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Action, Magnet, TorrentB64, Hash, Dir string
		Delete, DeleteTorrent                 bool
		Trackers                              []string
		TrackerText                           string // raw pasted tracker list, as copied from the internet
		Name, How                             string
		Down, Up                              int64
		On                                    bool
		Move                                  bool
		Sub, Paused, Seq, Keep                bool
		Cat                                   string
		Force, Temp                           bool
		Service, Key, Pass                    string
		SubName, SubB64                       string
		File                                  int
		At                                    int64
		Files                                 []torrentFileInfo
		Query                                 string
		Candidate                             metaCandidate
		Close                                 bool
		Action2                               string
		X, Y, W, H                            int
		Show                                  bool
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	if json.NewDecoder(r.Body).Decode(&q) != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	e := a.torrentEngine()
	switch q.Action {
	case "fonts":
		jsonOut(w, map[string]interface{}{"fonts": installedFonts(), "default": defaultSubFont})
	case "player-status":
		// True when mpv is already installed, so the page only warns about the one-time download when it is needed.
		jsonOut(w, map[string]bool{"installed": torrentPlayerAvailable()})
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
	case "meta-keys":
		k := loadMetaKeys(a.dir)
		out := map[string]bool{}
		for _, sv := range metaServices {
			out[sv] = k.get(sv) != ""
		}
		a.mu.Lock()
		on, adult := !a.state.NoMetaLookup, a.state.MetaAdult
		a.mu.Unlock()
		jsonOut(w, map[string]interface{}{"saved": out, "on": on, "adult": adult})
	case "meta-key-check":
		key := strings.TrimSpace(q.Key)
		if !metaKeyOK(q.Service, key) || !validMetaService(q.Service) {
			http.Error(w, "That does not look like a key. Copy it again from the service.", 400)
			return
		}
		jsonOut(w, map[string]string{"result": checkMetaKey(r.Context(), q.Service, key)})
	case "meta-key-set":
		// An empty key removes it. The key is stored sealed and is never sent back to the page.
		key := strings.TrimSpace(q.Key)
		if key != "" && !metaKeyOK(q.Service, key) {
			http.Error(w, "That does not look like a key. Copy it again from the service.", 400)
			return
		}
		k := loadMetaKeys(a.dir)
		if !k.set(q.Service, key) {
			http.Error(w, "Unknown metadata service", 400)
			return
		}
		if err := saveMetaKeys(a.dir, k); err != nil {
			http.Error(w, "The key could not be saved.", 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "meta-toggle":
		old := a.state.NoMetaLookup
		a.state.NoMetaLookup = !q.On
		if e := a.save(); e != nil {
			a.state.NoMetaLookup = old
			http.Error(w, e.Error(), 500)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "meta-clear":
		// Clearing the cache makes every card look its title up again from scratch, which is the way out of a
		// match that was cached wrongly or a failure that was cached while a source was down.
		n, err := a.metaCacheClear()
		if err != nil {
			http.Error(w, "The metadata cache could not be cleared", 500)
			return
		}
		sailLogC("META", "cache cleared: %d record(s) removed", n)
		jsonOut(w, map[string]interface{}{"ok": true, "removed": n})
	case "watch-window":
		// The pre-player status window. The page asks for it before it starts preparing the video and closes
		// it once the player is up; when no separate window can open the page uses its own inline card.
		id := watchWindowID(q.Hash, q.File, q.Name)
		if id == "" {
			jsonOut(w, map[string]bool{"window": false})
			return
		}
		if q.Close {
			closeAuxView("watch", id)
			jsonOut(w, map[string]bool{"window": true})
			return
		}
		if e := a.openAuxWindow("watch", id); e != nil {
			jsonOut(w, map[string]bool{"window": false})
			return
		}
		jsonOut(w, map[string]bool{"window": true})
	case "player-alive":
		// The card page asks this once it is open: when the player is up the card closes itself, which works even
		// when the window-close message is missed.
		jsonOut(w, map[string]bool{"playing": playerRunning.Load()})
	case "meta-adult":
		// Turning the setting on is locked behind the owner's password; turning it off never is, so it
		// can always be shut. On is stored with a signature from this install's lock, so the switch
		// cannot be turned on by editing the settings file or by copying it from another computer.
		if q.On && !adultLockCheck(a.dir, q.Pass) {
			http.Error(w, "Invalid password", 403)
			return
		}
		oldOn, oldSig := a.state.MetaAdult, a.state.MetaAdultSig
		if q.On {
			sig := adultSig(a.dir)
			if sig == "" {
				http.Error(w, "The password record is missing", 500)
				return
			}
			a.state.MetaAdult, a.state.MetaAdultSig = true, sig
		} else {
			a.state.MetaAdult, a.state.MetaAdultSig = false, ""
		}
		if e := a.save(); e != nil {
			a.state.MetaAdult, a.state.MetaAdultSig = oldOn, oldSig
			http.Error(w, e.Error(), 500)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "meta-lookup":
		if !isTorrentHash(q.Hash) {
			http.Error(w, "Invalid torrent", 400)
			return
		}
		e := a.metaLookup(q.Hash, q.Name, a.metaAdultOK())
		if e == nil {
			jsonOut(w, map[string]interface{}{"off": true})
			return
		}
		if e.Pending {
			jsonOut(w, map[string]interface{}{"pending": true})
			return
		}
		if e.Meta == nil {
			// The reason tells the window whether nothing answered or nothing matched, so a failed
			// lookup is not shown as an empty card.
			jsonOut(w, map[string]interface{}{"found": false, "reason": e.Reason})
			return
		}
		jsonOut(w, map[string]interface{}{"found": true, "candidate": e.Candidate, "meta": e.Meta, "query": e.SceneQuery, "files": a.metaFilesFor(q.Hash, e.Meta)})
	case "meta-search":
		// Off means nothing is looked up, the manual search included.
		if a.metaLookupOff() {
			http.Error(w, "Metadata lookup is turned off in Settings", 403)
			return
		}
		if q.Hash != "" && !isTorrentHash(q.Hash) {
			http.Error(w, "Invalid torrent", 400)
			return
		}
		keys := loadMetaKeys(a.dir)
		// A pasted release name is read the same way the automatic lookup reads it: the title and year come
		// out of it, and a site-date-cast name also gets the adult source's several readings.
		rel := parseReleaseName(q.Query)
		if strings.TrimSpace(rel.Title) == "" {
			rel.Title = q.Query
		}
		var cands []metaCandidate
		if sceneLookupApplies(rel) && a.metaAdultOK() {
			// A pasted scene name is resolved the way the automatic lookup resolves it, so the picker
			// lists the item's own scene instead of the performer's other videos.
			cands, _, _, _, _ = metaFind(r.Context(), keys, rel, q.Query, true)
		} else {
			cands, _, _, _ = metaSearch(r.Context(), metaProviders(keys, a.metaAdultOK()), q.Query, rel.Title, rel.Year, a.metaAdultOK())
		}
		// One row per title: the same series found at five providers is one entry with the providers under it,
		// not five rows the user has to tell apart by provider name.
		if len(cands) > 0 && q.Hash != "" {
			// Manual search found what the automatic lookup missed: drop its cached failure so the
			// card re-looks-up instead of showing "no match" for the rest of the retry window.
			if e := metaCacheRead(a.dir, q.Hash); e != nil && e.Failed {
				os.Remove(filepath.Join(metaCacheDir(a.dir), q.Hash+".json"))
			}
		}
		cands = mergeMetaCandidates(cands)
		if cands == nil {
			cands = []metaCandidate{}
		}
		jsonOut(w, map[string]interface{}{"candidates": cands, "adultoff": len(cands) == 0 && (rel.Adult || rel.Scene) && !a.metaAdultOK()})
	case "meta-pick":
		if a.metaLookupOff() {
			http.Error(w, "Metadata lookup is turned off in Settings", 403)
			return
		}
		if !isTorrentHash(q.Hash) || !validMetaCandidate(q.Candidate) || (q.Candidate.Adult && !a.metaAdultOK()) {
			http.Error(w, "Invalid metadata candidate", 400)
			return
		}
		m, err := a.metaPick(q.Hash, q.Name, q.Candidate, a.metaAdultOK())
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		jsonOut(w, map[string]interface{}{"found": true, "candidate": q.Candidate, "meta": m, "files": a.metaFilesFor(q.Hash, m)})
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
		opened, kept := a.queueTorrentAdd(m, q.TorrentB64, true)
		sailLogC("TORRENT", "browser handoff: separate add window %t, kept for the main window %t, magnet %t, torrent file %t", opened, kept, m != "", q.TorrentB64 != "")
		if !kept {
			// Nothing is waiting for this link, so the browser must keep it instead of the extension dropping it.
			http.Error(w, "Sail could not open the Add torrent window", 503)
			return
		}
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
		_, kept := a.queueTorrentAdd(m, q.TorrentB64, true)
		jsonOut(w, map[string]bool{"ok": kept})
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
		opened, _ := a.queueTorrentAdd(m, q.TorrentB64, false)
		jsonOut(w, map[string]bool{"window": opened})
		return
	case "pending":
		// One item belongs to one Add window and is handed over once. It used to stay here for 30 minutes, so every
		// hand-off leaked an entry until the 20-item cap silently stopped all further links.
		a.torrentMu.Lock()
		it, ok := a.torrentPending[q.Name]
		delete(a.torrentPending, q.Name)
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
			sailLogC("TORRENT", "the torrent could not be read for the Add window: %v", err)
			http.Error(w, err.Error(), 400)
			return
		}
		a.mu.Lock()
		info.Dir = a.nextDownloadFolder()
		a.mu.Unlock()
		a.metaLookup(info.Hash, info.Name, a.metaAdultOK())
		jsonOut(w, info)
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
		shortHash := q.Hash
		if len(shortHash) > 8 {
			shortHash = shortHash[:8]
		}
		// Every step of a confirm is logged, so an add that goes wrong leaves a line in the log even when the window
		// cannot show the reason: the confirm itself, the folder, the space check, the engine call and the result.
		sailLogC("TORRENT", "add confirmed: torrent %s, %d files, %d bytes, folder %q", shortHash, len(q.Files), need, dir)
		if !filepath.IsAbs(dir) {
			sailLogC("TORRENT", "add refused: the folder is not a full path: %q", dir)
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
			sailLogC("TORRENT", "add refused: the folder cannot be created: %v", err)
			http.Error(w, "Cannot use this folder: "+err.Error(), 400)
			return
		}
		// The space check measures the folder he picked, against the size of the files he kept, and it names both
		// numbers when it refuses, so a nearly full disk shows a reason instead of doing nothing.
		want := uint64(need) + uint64(need/50) + (16 << 20)
		if err := ensureDynamicSpace(dir, want); err != nil {
			sailLogC("TORRENT", "add refused: %v (the add needs %s)", err, humanBytes(int64(want)))
			http.Error(w, spaceRefusalMessage(dir, int64(want), err), 400)
			return
		}
		sailLogC("TORRENT", "add: space check passed for %s in %q", humanBytes(int64(want)), dir)
		if err := e.Start(q.Hash, skip, dir); err != nil {
			// A torrent that cannot start has to say why, in the log and in the window: it used to be a silent refusal
			// that closed the Add window with nothing in the list and nothing on screen.
			sailLogC("TORRENT", "the torrent could not start in %s: %v", dir, err)
			http.Error(w, torrentStartMessage(err), 400)
			return
		}
		a.rememberTorrentFolder(strings.TrimSpace(q.Dir))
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
		sailLogC("TORRENT", "add done: torrent %s started in %q", shortHash, dir)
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
	case "set-trackers", "add-trackers":
		// Trackers may be a list of addresses, one pasted blob in Trackers[0], and/or the raw
		// textarea in TrackerText. The reply always carries the accepted/rejected breakdown so
		// the window can say "added 18, skipped 2 (duplicate / Tor-only)" instead of the old
		// blanket "no valid tracker address" that rejected a whole pasted list.
		inputs := append([]string{}, q.Trackers...)
		if strings.TrimSpace(q.TrackerText) != "" {
			inputs = append(inputs, q.TrackerText)
		}
		var res trackerParseResult
		var err error
		if q.Action == "set-trackers" {
			res, err = e.SetTrackersReport(q.Hash, inputs)
		} else {
			res, err = e.AddTrackersReport(q.Hash, inputs)
		}
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"ok": false, "error": err.Error(),
				"accepted": res.Accepted, "rejected": res.Rejected,
			})
			return
		}
		jsonOut(w, map[string]interface{}{
			"ok": true, "accepted": res.Accepted, "rejected": res.Rejected,
			"added": len(res.Accepted), "skipped": len(res.Rejected),
		})
	case "trackers-refresh":
		e.ResetTrackerProbes(q.Hash)
		// Refreshing the tab on a peerless torrent is also a request for peers: re-announce.
		e.recoverPeersThrottled(q.Hash, "trackers refreshed", 15*time.Second)
		jsonOut(w, map[string]bool{"ok": true})
	case "stream-closed":
		// Whether a stream-only torrent is waiting for Keep/Delete, for a window that missed
		// the list poll carrying streamClosed.
		temp, closed := e.streamClosedPending(q.Hash)
		jsonOut(w, map[string]bool{"ok": true, "temp": temp, "closed": closed})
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
		// A real re-announce (known peers + DHT kick + tracker announce asking for peers),
		// not the old drop-and-re-add, which threw away the peer set and reset every file
		// priority — including a stream-only torrent's skipped episodes.
		e.ResetTrackerProbes(q.Hash)
		e.recoverPeersAsync(q.Hash, "force reannounce", true)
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
		// A stream-only torrent has its own cache folder; Delete on its row drops the stream and that cache.
		if e.StreamDelete(q.Hash) == nil {
			jsonOut(w, map[string]bool{"ok": true})
			return
		}
		if left := e.RemoveWithReport(q.Hash, q.Delete, q.DeleteTorrent); len(left) > 0 {
			// The entry is gone but the data is not: say which file stayed and why instead of leaving it silently.
			sailLogC("TORRENT", "%d file(s) of the removed torrent stay on disk, first: %s", len(left), left[0])
			jsonOut(w, map[string]interface{}{"ok": true, "notDeleted": left})
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	default:
		http.Error(w, "Unknown action", 400)
	}
}

func (a *App) torrentEngine() *torrentEngine {
	a.ensureTorrentPort()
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
