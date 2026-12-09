package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Playlist section of Video & audio. The playlist is listed once without opening each video (yt-dlp --flat-playlist).
// Chosen videos are then read one at a time in the background and each becomes an ordinary video download, so every
// per-video check that a single video goes through (formats confirmed from the source, no protected formats) still applies.

const (
	maxPlaylistEntries = 300
	playlistInfoLimit  = 120 * time.Second
)

type PlaylistEntry struct {
	Index       int     `json:"index"`
	Title       string  `json:"title"`
	URL         string  `json:"-"`
	Duration    float64 `json:"duration"`
	Unavailable bool    `json:"unavailable"`
}

type playlistInspection struct {
	App     *App
	URL     string
	Title   string
	Until   time.Time
	Entries []PlaylistEntry
}

var playlistInspections = struct {
	sync.Mutex
	Items map[string]playlistInspection
}{Items: map[string]playlistInspection{}}

type PlaylistFailure struct {
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

// PlaylistRun is the progress of the one background add that may run at a time.
type PlaylistRun struct {
	Running bool              `json:"running"`
	Total   int               `json:"total"`
	Done    int               `json:"done"`
	Added   int               `json:"added"`
	Failed  []PlaylistFailure `json:"failed"`
	Current string            `json:"current"`
	Folder  string            `json:"folder"`
	cancel  context.CancelFunc
}

type playlistFlat struct {
	Type    string `json:"_type"`
	Title   string `json:"title"`
	Entries []struct {
		ID         string  `json:"id"`
		Title      string  `json:"title"`
		URL        string  `json:"url"`
		WebpageURL string  `json:"webpage_url"`
		Duration   float64 `json:"duration"`
	} `json:"entries"`
}

func parsePlaylist(out []byte) (string, []PlaylistEntry, error) {
	var p playlistFlat
	if json.Unmarshal(out, &p) != nil {
		return "", nil, errors.New("Invalid media metadata")
	}
	if p.Type != "playlist" || len(p.Entries) == 0 {
		return "", nil, errors.New("This link is not a playlist, or the playlist is empty. Use Show formats above for a single video.")
	}
	var entries []PlaylistEntry
	for _, e := range p.Entries {
		raw := e.WebpageURL
		if raw == "" {
			raw = e.URL
		}
		title := strings.TrimSpace(e.Title)
		en := PlaylistEntry{Index: len(entries), Title: title, URL: raw, Duration: e.Duration}
		if validateURL(raw) != nil || title == "[Private video]" || title == "[Deleted video]" {
			en.Unavailable = true
		}
		if en.Title == "" {
			en.Title = raw
		}
		entries = append(entries, en)
		if len(entries) >= maxPlaylistEntries {
			break
		}
	}
	return strings.TrimSpace(p.Title), entries, nil
}

// playlistQuality: best, audio, or a height ceiling.
func validPlaylistQuality(q string) bool {
	if q == "best" || q == "audio" {
		return true
	}
	n, e := strconv.Atoi(q)
	return e == nil && n >= 144 && n <= 4320
}

// pickPlaylistChoice chooses one confirmed source format. A height ceiling takes the tallest format at or under it; if the
// video has nothing that small, it takes the smallest one it has. Frame rate and a known size break ties.
func pickPlaylistChoice(choices []VideoChoice, quality string) (VideoChoice, error) {
	if quality == "audio" {
		for _, c := range choices {
			if c.AudioOnly {
				return c, nil
			}
		}
		return VideoChoice{}, errors.New("This video has no audio stream Sail can confirm.")
	}
	limit := 1 << 30
	if quality != "best" {
		limit, _ = strconv.Atoi(quality)
	}
	var video []VideoChoice
	for _, c := range choices {
		if !c.AudioOnly {
			video = append(video, c)
		}
	}
	if len(video) == 0 {
		return VideoChoice{}, errors.New("No confirmed playable video format is available.")
	}
	better := func(x, y VideoChoice) bool {
		if x.Height != y.Height {
			return x.Height > y.Height
		}
		if x.FPS != y.FPS {
			return x.FPS > y.FPS
		}
		if x.HasAudio != y.HasAudio {
			return x.HasAudio
		}
		return x.EstSize > y.EstSize
	}
	var fit []VideoChoice
	for _, c := range video {
		if c.Height <= limit {
			fit = append(fit, c)
		}
	}
	if len(fit) == 0 {
		sort.SliceStable(video, func(i, j int) bool { return video[i].Height < video[j].Height })
		return video[0], nil
	}
	best := fit[0]
	for _, c := range fit[1:] {
		if better(c, best) {
			best = c
		}
	}
	return best, nil
}

func playlistNumberPrefix(i, total int) string {
	width := len(strconv.Itoa(total))
	if width < 2 {
		width = 2
	}
	return fmt.Sprintf("%0*d - ", width, i+1)
}

func (a *App) playlistAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Sail") != "1" {
		http.Error(w, "Forbidden", 403)
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+a.host && !strings.HasPrefix(o, "chrome-extension://") && !strings.HasPrefix(o, "moz-extension://") {
		http.Error(w, "Forbidden", 403)
		return
	}
	route := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	switch route {
	case "playlist-status":
		a.mu.Lock()
		run := PlaylistRun{Failed: []PlaylistFailure{}}
		if a.playlistRun != nil {
			run = *a.playlistRun
			run.Failed = append([]PlaylistFailure{}, run.Failed...)
		}
		a.mu.Unlock()
		jsonOut(w, run)
	case "playlist-cancel":
		a.mu.Lock()
		if a.playlistRun != nil && a.playlistRun.cancel != nil {
			a.playlistRun.cancel()
		}
		a.mu.Unlock()
		jsonOut(w, map[string]bool{"ok": true})
	case "playlist-info":
		a.playlistInfo(w, r)
	case "playlist-add":
		a.playlistAdd(w, r)
	case "playlist-summary":
		var q struct{ ID string }
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		sum, ok := a.playlistSummary(q.ID)
		if !ok {
			http.Error(w, "Not found", 404)
			return
		}
		jsonOut(w, sum)
	default:
		http.Error(w, "Not found", 404)
	}
}

func (a *App) playlistInfo(w http.ResponseWriter, r *http.Request) {
	var q struct{ URL string }
	if json.NewDecoder(r.Body).Decode(&q) != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	q.URL = strings.TrimSpace(q.URL)
	if e := validateURL(q.URL); e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	a.mu.Lock()
	quotaError := a.downloadQuotaExternalToolError()
	if quotaError == nil {
		a.quotaExternalOperations++
	}
	a.mu.Unlock()
	if quotaError != nil {
		http.Error(w, quotaError.Error(), 400)
		return
	}
	defer func() { a.mu.Lock(); a.quotaExternalOperations--; a.mu.Unlock() }()
	rt, e := a.videoToolRuntime()
	if e != nil {
		http.Error(w, "Some video tools are missing or damaged. Press Download tools in the banner or in External tools to repair them.", 400)
		return
	}
	defer rt.release()
	if _, e := os.Stat(rt.YT); e != nil {
		http.Error(w, "Video tools are not installed. Open External tools and download them.", 400)
		return
	}
	if runtime.GOOS == "windows" {
		for _, name := range []string{"deno.exe", "ffmpeg.exe", "ffprobe.exe"} {
			path := filepath.Join(rt.FFmpeg, name)
			if name == "deno.exe" {
				path = rt.Deno
			}
			if _, e := os.Stat(path); e != nil {
				http.Error(w, "Video tool missing: "+name+". Open External tools and download them.", 400)
				return
			}
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), playlistInfoLimit)
	defer cancel()
	args := append(rt.args(), "--yes-playlist", "--flat-playlist", "--skip-download", "--dump-single-json", "--playlist-end", strconv.Itoa(maxPlaylistEntries), "--", q.URL)
	cmd := exec.CommandContext(ctx, rt.YT, args...)
	configureVideoProcess(cmd)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	sailLogC("VIDEO", "tool yt-dlp: listing a playlist for %s", q.URL)
	out, e := cmd.Output()
	if e != nil {
		msg := stderr.String()
		if len(msg) > 1800 {
			msg = msg[len(msg)-1800:]
		}
		sailLogC("VIDEO", "tool yt-dlp playlist listing failed: %v | %s", e, msg)
		http.Error(w, friendlyVideoError(msg), 400)
		return
	}
	title, entries, e := parsePlaylist(out)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	playlistInspections.Lock()
	for id, i := range playlistInspections.Items {
		if time.Now().After(i.Until) {
			delete(playlistInspections.Items, id)
		}
	}
	if len(playlistInspections.Items) >= 16 {
		for id := range playlistInspections.Items {
			delete(playlistInspections.Items, id)
			break
		}
	}
	token := randomID(24)
	playlistInspections.Items[token] = playlistInspection{a, q.URL, title, time.Now().Add(30 * time.Minute), entries}
	playlistInspections.Unlock()
	jsonOut(w, map[string]interface{}{"title": title, "entries": entries, "inspection": token, "capped": len(entries) >= maxPlaylistEntries})
}

type playlistItem struct {
	Index   int
	Quality string
}

func (a *App) playlistAdd(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Inspection string
		Folder     string
		Subfolder  bool
		Number     bool
		Start      bool
		Items      []playlistItem
	}
	if json.NewDecoder(r.Body).Decode(&q) != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	playlistInspections.Lock()
	ins, ok := playlistInspections.Items[q.Inspection]
	playlistInspections.Unlock()
	if !ok || ins.App != a || time.Now().After(ins.Until) {
		http.Error(w, "Load the playlist again before adding videos.", 400)
		return
	}
	if len(q.Items) == 0 {
		http.Error(w, "Select at least one video.", 400)
		return
	}
	seen := map[int]bool{}
	for _, it := range q.Items {
		if it.Index < 0 || it.Index >= len(ins.Entries) || seen[it.Index] || ins.Entries[it.Index].Unavailable || !validPlaylistQuality(it.Quality) {
			http.Error(w, "The selection does not match the loaded playlist. Load the playlist again.", 400)
			return
		}
		seen[it.Index] = true
	}
	a.mu.Lock()
	folder := strings.TrimSpace(q.Folder)
	if folder == "" {
		folder = a.nextDownloadFolder()
	}
	if a.playlistRun != nil && a.playlistRun.Running {
		a.mu.Unlock()
		http.Error(w, "A playlist is still being added. Wait for it to finish or stop it first.", 400)
		return
	}
	if len(a.state.Jobs)+len(q.Items) > 2000 {
		a.mu.Unlock()
		http.Error(w, "List is full. Remove old entries first.", 400)
		return
	}
	if !filepath.IsAbs(folder) {
		a.mu.Unlock()
		http.Error(w, "Choose an absolute destination folder", 400)
		return
	}
	if q.Subfolder && strings.TrimSpace(ins.Title) != "" {
		folder = filepath.Join(folder, strings.TrimRight(safeName(ins.Title), " ."))
	}
	if a.folderInsideCredentials(folder) {
		a.mu.Unlock()
		http.Error(w, "Choose a folder outside Sail's private saved-logins folder", 400)
		return
	}
	if e := os.MkdirAll(folder, 0700); e != nil {
		a.mu.Unlock()
		http.Error(w, e.Error(), 400)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &PlaylistRun{Running: true, Total: len(q.Items), Failed: []PlaylistFailure{}, Folder: folder, cancel: cancel}
	a.playlistRun = run
	a.watchPlaylist(run, q.Inspection, ins.Title)
	// Same rule as the review dialog: only a destination actually used is remembered.
	oldRecent, oldLast := a.state.RecentFolders, a.state.LastDownloadFolder
	a.state.LastDownloadFolder = filepath.Dir(folder)
	if !q.Subfolder {
		a.state.LastDownloadFolder = folder
	}
	a.state.RecentFolders = recentFoldersWith(a.state.RecentFolders, a.state.LastDownloadFolder)
	if e := a.save(); e != nil {
		a.state.RecentFolders, a.state.LastDownloadFolder = oldRecent, oldLast
	}
	a.mu.Unlock()
	items := append([]playlistItem(nil), q.Items...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].Index < items[j].Index })
	total := len(ins.Entries)
	safeGo("a playlist download", func() { a.playlistWorker(ctx, run, ins, items, folder, q.Number, q.Start, q.Inspection, total) })
	jsonOut(w, map[string]interface{}{"total": len(items), "folder": folder})
}

func (a *App) playlistWorker(ctx context.Context, run *PlaylistRun, ins playlistInspection, items []playlistItem, folder string, number, start bool, token string, total int) {
	finish := func() {
		a.mu.Lock()
		run.Running = false
		run.Current = ""
		a.mu.Unlock()
	}
	defer finish()
	fail := func(title, reason string) {
		a.mu.Lock()
		run.Failed = append(run.Failed, PlaylistFailure{title, reason})
		run.Done++
		a.mu.Unlock()
	}
	rt, e := a.videoToolRuntime()
	if e != nil {
		for _, it := range items {
			fail(ins.Entries[it.Index].Title, "Some video tools are missing or damaged. Press Download tools in the banner or in External tools to repair them.")
		}
		return
	}
	defer rt.release()
	for n, it := range items {
		en := ins.Entries[it.Index]
		if ctx.Err() != nil {
			a.mu.Lock()
			for _, rest := range items[n:] {
				run.Failed = append(run.Failed, PlaylistFailure{ins.Entries[rest.Index].Title, "Stopped before this video was added."})
				run.Done++
			}
			a.mu.Unlock()
			return
		}
		a.mu.Lock()
		run.Current = en.Title
		a.mu.Unlock()
		info, e := extractVideoInfoWithRuntime(ctx, en.URL, rt)
		if e != nil {
			fail(en.Title, e.Error())
			continue
		}
		choices, e := buildVideoChoices(info)
		if e != nil {
			fail(en.Title, e.Error())
			continue
		}
		choice, e := pickPlaylistChoice(choices, it.Quality)
		if e != nil {
			fail(en.Title, e.Error())
			continue
		}
		outputExt := choice.Ext
		if choice.AudioOnly {
			outputExt = "mp3"
		} else if len(choice.FormatIDs) > 1 {
			outputExt = "mkv"
		}
		base := strings.TrimSpace(info.Title)
		if base == "" {
			base = en.Title
		}
		if number {
			base = playlistNumberPrefix(it.Index, total) + base
		}
		acceptance := "playlist:" + token + ":" + strconv.Itoa(it.Index)
		a.mu.Lock()
		dup := false
		for _, existing := range a.state.Jobs {
			dup = dup || existing.RequestID == acceptance
		}
		if dup {
			run.Done++
			a.mu.Unlock()
			continue
		}
		queue := a.queueByID("main")
		j := &Job{VideoOutputExt: outputExt, RequestID: acceptance, VideoFormat: choice.Format, VideoFormatIDs: choice.FormatIDs, VideoChoiceLabel: choice.Label, VideoEstimate: choice.EstSize, VideoAudioKnown: choice.HasAudio, ID: randomID(8), URL: en.URL, Name: choice.Label, Status: "queued", QueueID: "main", Decision: "accepted", Folder: folder, Total: -1, Source: "yt-dlp playlist", VideoHeight: choice.Height, AudioOnly: choice.AudioOnly, VideoName: videoBaseName(base), IsVideo: true, ETA: -1}
		j.TempFolder = a.state.TemporaryFolder
		a.suggestJobCategory(j, false)
		oldRunning, oldPaused := false, a.state.QueuePaused
		if queue != nil {
			oldRunning = queue.Running
		}
		a.state.Jobs = append(a.state.Jobs, j)
		if start && queue != nil {
			queue.Running = true
			a.state.QueuePaused = false
		} else if queue != nil {
			// "Add to queue": the waiting queue stays held until the user starts it.
			j.BatchHeld = false
			queue.Running = false
			a.state.QueuePaused = true
		}
		if e := a.save(); e != nil {
			a.state.Jobs = a.state.Jobs[:len(a.state.Jobs)-1]
			if queue != nil {
				queue.Running = oldRunning
			}
			a.state.QueuePaused = oldPaused
			run.Failed = append(run.Failed, PlaylistFailure{en.Title, e.Error()})
			run.Done++
			a.mu.Unlock()
			continue
		}
		run.Added++
		run.Done++
		a.mu.Unlock()
	}
}
