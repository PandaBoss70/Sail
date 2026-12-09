package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ToolRelease struct {
	Version, Asset, URL, SHA256, Page string
	Size                              int64
}
type ToolStatus struct{ ID, Name, Path, Version, Error string }
type toolReleaseAsset struct {
	Name   string
	URL    string `json:"browser_download_url"`
	Digest string
	Size   int64
}
type toolProviderRelease struct {
	Tag               string `json:"tag_name"`
	Page              string `json:"html_url"`
	Draft, Prerelease bool
	Assets            []toolReleaseAsset
}

var toolProviders = map[string]string{"yt-dlp": "yt-dlp/yt-dlp", "deno": "denoland/deno", "ffmpeg": "GyanD/codexffmpeg", "m3u8dl": "nilaoda/N_m3u8DL-RE", "mpv": "shinchiro/mpv-winbuild-cmake"}
var toolProbeMu sync.Mutex

func toolReleaseAssetMatches(id, name string) bool {
	switch id {
	case "yt-dlp":
		return name == "yt-dlp.exe"
	case "deno":
		return name == "deno-x86_64-pc-windows-msvc.zip"
	case "ffmpeg":
		return strings.HasPrefix(name, "ffmpeg-") && strings.HasSuffix(name, "-full_build-shared.zip")
	case "mpv":
		return mpvAssetRe.MatchString(name)
	case "m3u8dl":
		return regexp.MustCompile(`^N_m3u8DL-RE_v[0-9]+\.[0-9]+\.[0-9]+(-beta)?_win-x64_[0-9]{8}\.zip$`).MatchString(name)
	}
	return false
}
func trustedToolAssetURL(raw, repo string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Host == "github.com" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && !strings.Contains(u.EscapedPath(), "%") && !strings.Contains(u.Path, "/../") && !strings.Contains(u.Path, "/./") && strings.HasPrefix(u.Path, "/"+repo+"/releases/download/")
}
func stableToolTag(id, tag string) bool {
	pattern := map[string]string{"yt-dlp": `^20[0-9]{2}\.[0-9]{2}\.[0-9]{2}$`, "deno": `^v[0-9]+\.[0-9]+\.[0-9]+$`, "ffmpeg": `^[0-9]+\.[0-9]+(\.[0-9]+)?$`, "m3u8dl": `^v[0-9]+\.[0-9]+\.[0-9]+(-beta)?$`, "mpv": `^[0-9]{8}$`}[id]
	return pattern != "" && regexp.MustCompile(pattern).MatchString(tag)
}
func selectToolReleases(id string, raw []toolProviderRelease) []ToolRelease {
	repo := toolProviders[id]
	out := []ToolRelease{}
	seen := map[string]bool{}
	if repo == "" {
		return out
	}
	for _, r := range raw {
		// A provider's moving master/autobuild is not a stable recommendation.
		// Keep FFmpeg builds available for explicit choice, labelled by their real tags.
		if r.Draft || r.Prerelease || !stableToolTag(id, r.Tag) {
			continue
		}
		for _, a := range r.Assets {
			if !toolReleaseAssetMatches(id, a.Name) || !trustedToolAssetURL(a.URL, repo) || seen[r.Tag] {
				continue
			}
			hash := strings.TrimPrefix(a.Digest, "sha256:")
			b, e := hex.DecodeString(hash)
			if !strings.HasPrefix(a.Digest, "sha256:") || e != nil || len(b) != 32 || a.Size <= 0 {
				continue
			}
			seen[r.Tag] = true
			out = append(out, ToolRelease{r.Tag, a.Name, a.URL, hash, r.Page, a.Size})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return toolVersionNewer(out[i].Version, out[j].Version) })
	return out
}
func toolVersionNewer(a, b string) bool {
	aa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	bb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(aa) || i < len(bb); i++ {
		x, y := 0, 0
		if i < len(aa) {
			x, _ = strconv.Atoi(aa[i])
		}
		if i < len(bb) {
			y, _ = strconv.Atoi(bb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}
func fetchToolReleases(ctx context.Context, id string) ([]ToolRelease, error) {
	repo := toolProviders[id]
	if repo == "" {
		return nil, errors.New("Unknown external tool")
	}
	body, e := fetchGitHubCatalog(ctx, "tool-"+id, "https://api.github.com/repos/"+repo+"/releases?per_page=30", "Sail-Tool-Manager")
	if e != nil {
		return nil, errors.New("Tool release provider unavailable")
	}
	var raw []toolProviderRelease
	if e = json.Unmarshal(body, &raw); e != nil {
		return nil, e
	}
	return selectToolReleases(id, raw), nil
}

type toolProbeBuffer struct{ data bytes.Buffer }

func (b *toolProbeBuffer) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > 65536 {
		return 0, errors.New("Tool version output exceeded limit")
	}
	return b.data.Write(p)
}
func localToolStatuses(ctx context.Context) []ToolStatus { return localToolStatusesFor(ctx, nil) }

var toolVersionCache = struct {
	sync.Mutex
	m map[string]string
}{m: map[string]string{}}

func localToolStatusesFor(ctx context.Context, rt *VideoToolRuntime) []ToolStatus {
	toolProbeMu.Lock()
	defer toolProbeMu.Unlock()
	out := []ToolStatus{}
	for _, v := range []struct{ id, name, binary, arg string }{{"yt-dlp", "yt-dlp", "yt-dlp", "--version"}, {"deno", "Deno", "deno", "--version"}, {"ffmpeg", "FFmpeg", "ffmpeg", "-version"}, {"ffprobe", "ffprobe", "ffprobe", "-version"}} {
		name := v.binary
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		path := toolPath(name)
		if rt != nil {
			switch v.id {
			case "yt-dlp":
				path = rt.YT
			case "deno":
				path = rt.Deno
			case "ffmpeg":
				path = filepath.Join(rt.FFmpeg, name)
			case "ffprobe":
				path = filepath.Join(rt.FFmpeg, name)
			}
		}
		s := ToolStatus{ID: v.id, Name: v.name, Path: path}
		fi, e := os.Stat(path)
		if e != nil {
			s.Error = "Not installed"
			sailLogC("TOOLS", "tool %s: not installed (%s)", v.name, filepath.Base(path))
			out = append(out, s)
			continue
		}
		// A tool file that has not changed has not changed its version either, so a repeat check reuses the answer.
		cacheKey := path + "|" + strconv.FormatInt(fi.Size(), 10) + "|" + strconv.FormatInt(fi.ModTime().UnixNano(), 10)
		toolVersionCache.Lock()
		cachedVersion, hit := toolVersionCache.m[cacheKey]
		toolVersionCache.Unlock()
		if hit {
			s.Version = cachedVersion
			out = append(out, s)
			continue
		}
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		cmd := exec.CommandContext(c, path, v.arg)
		quietProcess(cmd)
		var output toolProbeBuffer
		cmd.Stdout = &output
		e = cmd.Run()
		b := output.data.Bytes()
		cancel()
		if e != nil {
			s.Error = "Version check failed"
			sailLogC("TOOLS", "tool %s: version check failed at %s: %v", v.name, filepath.Base(path), e)
		} else {
			line := strings.SplitN(string(b), "\n", 2)[0]
			if len(line) > 250 {
				line = line[:250]
			}
			s.Version = strings.TrimSpace(line)
			sailLogC("TOOLS", "tool %s: %s", v.name, s.Version)
			toolVersionCache.Lock()
			toolVersionCache.m[cacheKey] = s.Version
			toolVersionCache.Unlock()
		}
		out = append(out, s)
	}
	// mpv plays torrents. It is listed with the other tools; its version is the release Sail recorded when it installed it.
	ms := ToolStatus{ID: "mpv", Name: "mpv", Path: mpvPath()}
	if v := mpvInstalledVersion(); v != "" {
		ms.Version = v
	} else {
		ms.Error = "Not installed"
	}
	return append(out, ms)
}

// toolsRequest is one call from the External tools page or the launch check.
type toolsRequest struct {
	Action, ID            string
	ExpectedSettingsToken string
	Selection             map[string]string
	Update, Append, Mpv   bool
	MpvVersion            string
	Refresh               bool
}

func (a *App) toolsAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Sail") != "1" {
		http.Error(w, "Forbidden", 403)
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+a.host {
		http.Error(w, "Forbidden", 403)
		return
	}
	var q toolsRequest
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&q) != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	switch q.Action {
	case "status":
		statusStarted := time.Now()
		defer func() { sailLogC("TOOLS", "tools: status answered in %d ms", time.Since(statusStarted).Milliseconds()) }()
		answer, ready := a.toolStatusAnswer(q.Refresh)
		if ready && answer.err != "" {
			http.Error(w, answer.err, 400)
			return
		}
		if !ready {
			// The first answer is still being computed. Say so rather than make this request wait for it.
			jsonOut(w, toolStatusPending)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(answer.body)
	case "progress":
		jsonOut(w, toolProgressSnapshot())
	case "reset-bundled":
		if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
			http.Error(w, "Managed releases currently target Windows x64", 400)
			return
		}
		if !a.toolApplyMu.TryLock() {
			http.Error(w, "Another external-tools change is in progress", 409)
			return
		}
		defer a.toolApplyMu.Unlock()
		if e := a.resetManagedToolsToBundled(); e != nil {
			http.Error(w, e.Error(), 409)
			return
		}
		invalidateToolStatus()
		jsonOut(w, map[string]interface{}{"ok": true})
	case "apply":
		if !a.toolApplyMu.TryLock() {
			http.Error(w, "Another external-tools change is in progress", 409)
			return
		}
		if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
			a.toolApplyMu.Unlock()
			http.Error(w, "Managed releases currently target Windows x64", 400)
			return
		}
		// Require all groups, including explicit bundled choices, for an atomic profile.
		if validateManagedToolSelection(q.Selection, streamBoundaryEnforced) != nil {
			a.toolApplyMu.Unlock()
			http.Error(w, "Invalid managed tool selection", 400)
			return
		}
		reg, e := a.managedToolRegistry()
		if e != nil {
			a.toolApplyMu.Unlock()
			http.Error(w, e.Error(), 400)
			return
		}
		// Do not download hundreds of MB only to discover a currently active lease.
		if !reg.mu.TryLock() {
			a.toolApplyMu.Unlock()
			http.Error(w, "External tools are in use. Try again after video work finishes", 409)
			return
		}
		reg.mu.Unlock()
		currentVersions := map[string]string{}
		current, releaseCurrent := reg.acquire()
		currentPackageToken := settingsToken(current)
		for group, id := range current {
			for _, retained := range reg.retained(group) {
				if retained.Package == id {
					currentVersions[group] = retained.Version
					break
				}
			}
		}
		releaseCurrent()
		if q.ExpectedSettingsToken != "" && settingsToken(currentVersions) != q.ExpectedSettingsToken {
			a.toolApplyMu.Unlock()
			http.Error(w, "Settings changed in another window. Cancel to reload saved values before applying.", 409)
			return
		}
		// The downloads and the checks behind them take minutes. They run in the background so that no request
		// waits for them; the page follows them through the progress action.
		toolProgressBegin(nil, nil)
		go func() {
			defer a.toolApplyMu.Unlock()
			defer invalidateToolStatus()
			if e := a.runToolApply(q, currentPackageToken); e != nil {
				sailLogC("TOOLS", "tools apply: %v", e)
				toolProgressEnd(e.Error())
				return
			}
			toolProgressEnd("")
		}()
		jsonOut(w, map[string]interface{}{"ok": true, "started": true})
	case "mpv-install":
		if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
			http.Error(w, "Managed releases currently target Windows x64", 400)
			return
		}
		if !a.toolApplyMu.TryLock() {
			http.Error(w, "Another external-tools change is in progress", 409)
			return
		}
		toolProgressBegin(nil, nil)
		go func() {
			defer a.toolApplyMu.Unlock()
			defer invalidateToolStatus()
			if e := installMpv(context.Background(), q.MpvVersion, q.Update, q.Append); e != nil {
				sailLogC("TOOLS", "mpv install: %v", e)
				toolProgressEnd(e.Error())
				return
			}
			toolProgressEnd("")
		}()
		jsonOut(w, map[string]interface{}{"ok": true, "started": true})
	case "releases":
		if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
			http.Error(w, "Managed releases currently target Windows x64", 400)
			return
		}
		// The release list is a GitHub read that can take seconds per tool, so it runs in the background and the
		// page collects it with releases-result instead of holding this request open.
		startToolReleases(q.ID)
		jsonOut(w, map[string]interface{}{"started": true})
	case "releases-result":
		jsonOut(w, toolReleasesAnswer(q.ID))
	default:
		http.Error(w, "Unknown tool action", 400)
	}
}

// runToolApply downloads the packages the apply action named and switches the profile to them. It runs in the
// background: the request that started it has already answered.
func (a *App) runToolApply(q toolsRequest, currentPackageToken string) error {
	ctx := context.Background()
	reg, e := a.managedToolRegistry()
	if e != nil {
		return e
	}
	current, releaseCurrent := reg.acquire()
	next := ManagedToolSelection{}
	// While the stream tool is hidden (stream downloads off) the request cannot name it. A profile that already
	// holds one keeps that entry unchanged instead of silently losing it.
	if !streamBoundaryEnforced {
		if id := current["m3u8dl"]; id != "" && !damagedManagedGroups(reg, ManagedToolSelection{"m3u8dl": id})["m3u8dl"] {
			next["m3u8dl"] = id
		}
	}
	releaseCurrent()
	// List what must be downloaded, with sizes, so the progress view is complete from the start.
	fetched := map[string][]ToolRelease{}
	var planGroups []string
	planSizes := map[string]int64{}
	for _, group := range []string{"yt-dlp", "deno", "ffmpeg", "m3u8dl"} {
		version := q.Selection[group]
		if version == "" {
			continue
		}
		have := false
		for _, local := range reg.retained(group) {
			if local.Version == version {
				have = true
				break
			}
		}
		if have {
			continue
		}
		if rels, fe := fetchToolReleases(ctx, group); fe == nil {
			fetched[group] = rels
			for _, rel := range rels {
				if rel.Version == version {
					planGroups = append(planGroups, group)
					planSizes[group] = rel.Size
				}
			}
		}
	}
	// mpv goes through the same install run, so it has its own row and counts in the overall total.
	wantMpv := q.Mpv && (mpvInstalledVersion() == "" || q.Update || q.MpvVersion != "" && q.MpvVersion != mpvInstalledVersion())
	if wantMpv {
		planGroups = append(planGroups, "mpv")
		if rels, fe := fetchToolReleases(ctx, "mpv"); fe == nil && len(rels) > 0 {
			planSizes["mpv"] = rels[0].Size
		}
	}
	toolProgressBegin(planGroups, planSizes)
	for _, group := range []string{"yt-dlp", "deno", "ffmpeg", "m3u8dl"} {
		version := q.Selection[group]
		if version == "" {
			continue
		}
		localFound := false
		for _, local := range reg.retained(group) {
			if local.Version == version {
				next[group] = local.Package
				localFound = true
				break
			}
		}
		if localFound {
			continue
		}
		releases, cached := fetched[group]
		if !cached {
			releases, e = fetchToolReleases(ctx, group)
			if e != nil {
				return e
			}
		}
		found := false
		for _, release := range releases {
			if release.Version == version {
				found = true
				toolProgressSet(group, "downloading")
				id, e := reg.installPackage(ctx, group, release)
				if e != nil {
					return e
				}
				toolProgressSet(group, "done")
				next[group] = id
				break
			}
		}
		if !found {
			return errors.New("Selected stable release is no longer in the provider catalog")
		}
	}
	if e = reg.switchSelectionIfCurrent(next, currentPackageToken); e != nil {
		return errors.New("Verified packages were kept, but the profile was not changed. " + e.Error())
	}
	if wantMpv {
		if e := installMpv(ctx, q.MpvVersion, q.Update, false); e != nil {
			return e
		}
	}
	return nil
}

// A tools status request must not hash the installed packages or wait for a tool to answer --version: both take
// seconds on a real machine. The answer is computed in the background, served from memory, and dropped whenever a
// tool is installed or the profile changes, so the next answer is built from the new files.
type toolStatusAnswer struct {
	body []byte
	err  string
	at   time.Time
	ok   bool
}

var toolStatusCache = struct {
	sync.Mutex
	answer  toolStatusAnswer
	running bool
	// gen counts installs and profile changes. An answer that was being built while one of them happened is
	// dropped instead of being stored, so a check that starts during an install never becomes the next answer.
	gen uint64
}{}

// toolStatusFreshFor is how long a computed answer is reused before a background refresh replaces it.
const toolStatusFreshFor = 5 * time.Minute

// toolStatusPending is what a status request answers before the first background computation has finished.
var toolStatusPending = map[string]interface{}{"checking": true, "tools": []ToolStatus{}, "platform": runtime.GOOS + "/" + runtime.GOARCH, "retained": map[string][]RetainedToolRelease{}, "selection": map[string]string{}, "selectionToken": "", "supported": runtime.GOOS == "windows" && runtime.GOARCH == "amd64"}

// invalidateToolStatus drops the cached answer and the cached version strings after an install or a profile change.
func invalidateToolStatus() {
	toolStatusCache.Lock()
	toolStatusCache.answer = toolStatusAnswer{}
	toolStatusCache.gen++
	toolStatusCache.Unlock()
	toolVersionCache.Lock()
	toolVersionCache.m = map[string]string{}
	toolVersionCache.Unlock()
}

// toolStatusAnswer returns the last computed answer and starts a background refresh when the answer is missing,
// old, or asked for. It never does that work itself.
func (a *App) toolStatusAnswer(refresh bool) (toolStatusAnswer, bool) {
	toolStatusCache.Lock()
	defer toolStatusCache.Unlock()
	answer := toolStatusCache.answer
	if refresh || !answer.ok || time.Since(answer.at) > toolStatusFreshFor {
		if !toolStatusCache.running {
			toolStatusCache.running = true
			go a.refreshToolStatus()
		}
	}
	return answer, answer.ok
}

// warmToolStatus computes the first answer at start, so the first status request already has it.
func (a *App) warmToolStatus() {
	toolStatusCache.Lock()
	if toolStatusCache.running || toolStatusCache.answer.ok {
		toolStatusCache.Unlock()
		return
	}
	toolStatusCache.running = true
	toolStatusCache.Unlock()
	go a.refreshToolStatus()
}

// refreshToolStatus computes one answer in the background. A failure is kept as the answer, so the page can show
// it; the next forced check tries again.
func (a *App) refreshToolStatus() {
	toolStatusCache.Lock()
	gen := toolStatusCache.gen
	toolStatusCache.Unlock()
	body, e := a.buildToolStatus()
	toolStatusCache.Lock()
	toolStatusCache.running = false
	if gen != toolStatusCache.gen {
		// A tool was installed or the profile changed while this answer was being built.
		toolStatusCache.Unlock()
		return
	}
	if e != nil {
		toolStatusCache.answer = toolStatusAnswer{err: e.Error(), at: time.Now(), ok: true}
	} else {
		toolStatusCache.answer = toolStatusAnswer{body: body, at: time.Now(), ok: true}
	}
	toolStatusCache.Unlock()
}

// A releases request reads GitHub's release list for one tool. That read can take seconds per tool, so it runs in
// the background and the page collects the answer with releases-result.
type toolReleasesState struct {
	Running  bool          `json:"running"`
	Releases []ToolRelease `json:"releases,omitempty"`
	Error    string        `json:"error,omitempty"`
}

var toolReleasesCache = struct {
	sync.Mutex
	m map[string]toolReleasesState
}{m: map[string]toolReleasesState{}}

// toolReleasesFetch is the network read behind the release list; tests replace it.
var toolReleasesFetch = fetchToolReleases

// startToolReleases starts the read for one tool unless it is already running, and returns at once.
func startToolReleases(id string) {
	toolReleasesCache.Lock()
	if st, ok := toolReleasesCache.m[id]; ok && st.Running {
		toolReleasesCache.Unlock()
		return
	}
	toolReleasesCache.m[id] = toolReleasesState{Running: true}
	toolReleasesCache.Unlock()
	go func() {
		releases, e := toolReleasesFetch(context.Background(), id)
		st := toolReleasesState{Releases: releases}
		if e != nil {
			st.Error = e.Error()
		}
		toolReleasesCache.Lock()
		toolReleasesCache.m[id] = st
		toolReleasesCache.Unlock()
	}()
}

// toolReleasesAnswer is the last read for one tool, and whether it is still running.
func toolReleasesAnswer(id string) toolReleasesState {
	toolReleasesCache.Lock()
	defer toolReleasesCache.Unlock()
	return toolReleasesCache.m[id]
}

// buildToolStatus is the whole status answer: every tool version, the profile and the retained packages.
func (a *App) buildToolStatus() ([]byte, error) {
	rt, snap, damaged, e := a.videoToolRuntimeForStatus()
	if e != nil {
		sailLogC("TOOLS", "tools status: could not open the tools registry: %v", e)
		return nil, errors.New("Sail could not open its tools folder. Press Check tools again.")
	}
	defer rt.release()
	selection := map[string]string{}
	retained := map[string][]RetainedToolRelease{}
	if runtime.GOOS == "windows" {
		reg, e := a.managedToolRegistry()
		if e != nil {
			return nil, e
		}
		for _, group := range []string{"yt-dlp", "deno", "ffmpeg", "m3u8dl"} {
			retained[group] = reg.retained(group)
		}
		for group, id := range snap {
			if damaged[group] {
				continue
			}
			var receipt ToolPackageReceipt
			b, e := os.ReadFile(filepath.Join(reg.root, "packages", group, id, "receipt.dpapi"))
			if e == nil {
				b, e = unprotectLocal(b)
			}
			if e == nil {
				e = json.Unmarshal(b, &receipt)
			}
			if e != nil {
				damaged[group] = true
				continue
			}
			selection[group] = receipt.Version
		}
	}
	statuses := localToolStatusesFor(context.Background(), rt)
	markDamagedToolStatuses(statuses, damaged)
	return json.Marshal(map[string]interface{}{"tools": statuses, "platform": runtime.GOOS + "/" + runtime.GOARCH, "retained": retained, "selection": selection, "selectionToken": settingsToken(selection), "supported": runtime.GOOS == "windows" && runtime.GOARCH == "amd64"})
}

// validateManagedToolSelection checks the exact set of tool groups an Apply may name. The three base tools are always
// required, including explicit bundled (empty) choices, so the profile is atomic. The stream tool is required when
// stream downloads are available and refused when they are not. Unknown groups and unstable tags are refused.
func validateManagedToolSelection(sel map[string]string, streamEnabled bool) error {
	want := map[string]bool{"yt-dlp": true, "deno": true, "ffmpeg": true}
	if streamEnabled {
		want["m3u8dl"] = true
	}
	if len(sel) != len(want) {
		return errors.New("invalid managed tool selection")
	}
	for group, version := range sel {
		if !want[group] || toolProviders[group] == "" || version != "" && !stableToolTag(group, version) {
			return errors.New("invalid managed tool selection")
		}
	}
	return nil
}

// markDamagedToolStatuses reports every tool of a damaged group as missing so the start check can repair it.
func markDamagedToolStatuses(statuses []ToolStatus, damaged map[string]bool) {
	for i := range statuses {
		group := statuses[i].ID
		if group == "ffprobe" {
			group = "ffmpeg"
		}
		if damaged[group] {
			statuses[i].Version = ""
			statuses[i].Error = "Missing or damaged"
		}
	}
}
