package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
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
	pattern := map[string]string{"yt-dlp": `^20[0-9]{2}\.[0-9]{2}\.[0-9]{2}$`, "deno": `^v[0-9]+\.[0-9]+\.[0-9]+$`, "ffmpeg": `^[0-9]+\.[0-9]+(\.[0-9]+)?$`, "m3u8dl": `^v[0-9]+\.[0-9]+\.[0-9]+(-beta)?$`, "mpv": `^[0-9]{8}$`, "mpv-mac": `^v[0-9]+\.[0-9]+\.[0-9]+$`}[id]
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
	raw, e := fetchToolProviderReleases(ctx, repo)
	if e != nil {
		return nil, e
	}
	if id == "mpv-mac" {
		return macMpvReleases(raw), nil
	}
	return selectToolReleases(id, raw), nil
}

// fetchToolProviderReleases reads a provider's GitHub release list (api.github.com only, bounded size and time).
func fetchToolProviderReleases(ctx context.Context, repo string) ([]toolProviderRelease, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/"+repo+"/releases?per_page=30", nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "Sail-Tool-Manager")
	req.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || r.URL.Host != "api.github.com" || len(via) > 3 {
			return errors.New("Untrusted tool catalog redirect")
		}
		return nil
	}}
	resp, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("Tool release provider unavailable")
	}
	var raw []toolProviderRelease
	if e = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&raw); e != nil {
		return nil, e
	}
	return raw, nil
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
		if macMpvActive() {
			// macOS 13-14 without Homebrew's mpv: the official build cannot run, so say what is needed.
			if _, ok, reason := mpvMacPlayerPath(); !ok && reason != "" {
				ms.Error = reason
			}
		}
	}
	return append(out, ms)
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
	var q struct {
		Action, ID            string
		ExpectedSettingsToken string
		Selection             map[string]string
		Update, Append, Mpv   bool
		MpvVersion            string
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&q) != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	switch q.Action {
	case "status":
		statusStarted := time.Now()
		defer func() { sailLogC("TOOLS", "tools: status answered in %d ms", time.Since(statusStarted).Milliseconds()) }()
		rt, snap, damaged, e := a.videoToolRuntimeForStatus()
		if e != nil {
			sailLogC("TOOLS", "tools status: could not open the tools registry: %v", e)
			http.Error(w, "Sail could not open its tools folder. Press Check tools again.", 400)
			return
		}
		defer rt.release()
		selection := map[string]string{}
		retained := map[string][]RetainedToolRelease{}
		if runtime.GOOS == "windows" {
			reg, e := a.managedToolRegistry()
			if e != nil {
				http.Error(w, e.Error(), 400)
				return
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
		statuses := localToolStatusesFor(r.Context(), rt)
		markDamagedToolStatuses(statuses, damaged)
		jsonOut(w, map[string]interface{}{"tools": statuses, "platform": runtime.GOOS + "/" + runtime.GOARCH, "retained": retained, "selection": selection, "selectionToken": settingsToken(selection), "supported": runtime.GOOS == "windows" && runtime.GOARCH == "amd64"})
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
		jsonOut(w, map[string]interface{}{"ok": true})
	case "apply":
		if !a.toolApplyMu.TryLock() {
			http.Error(w, "Another external-tools change is in progress", 409)
			return
		}
		defer a.toolApplyMu.Unlock()
		if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
			http.Error(w, "Managed releases currently target Windows x64", 400)
			return
		}
		// Require all groups, including explicit bundled choices, for an atomic profile.
		if validateManagedToolSelection(q.Selection, streamBoundaryEnforced) != nil {
			http.Error(w, "Invalid managed tool selection", 400)
			return
		}
		reg, e := a.managedToolRegistry()
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		// Do not download hundreds of MB only to discover a currently active lease.
		if !reg.mu.TryLock() {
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
			http.Error(w, "Settings changed in another window. Cancel to reload saved values before applying.", 409)
			return
		}
		next := ManagedToolSelection{}
		// While the stream tool is hidden (stream downloads off) the request cannot name it. A profile that already
		// holds one keeps that entry unchanged instead of silently losing it.
		if !streamBoundaryEnforced {
			if id := current["m3u8dl"]; id != "" && !damagedManagedGroups(reg, ManagedToolSelection{"m3u8dl": id})["m3u8dl"] {
				next["m3u8dl"] = id
			}
		}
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
			if rels, fe := fetchToolReleases(r.Context(), group); fe == nil {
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
			if rels, fe := fetchToolReleases(r.Context(), "mpv"); fe == nil && len(rels) > 0 {
				planSizes["mpv"] = rels[0].Size
			}
		}
		toolProgressBegin(planGroups, planSizes)
		progressErr := "Tools could not be installed"
		defer func() {
			if progressErr == "" {
				toolProgressEnd("")
			} else {
				toolProgressEnd(progressErr)
			}
		}()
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
				var e error
				releases, e = fetchToolReleases(r.Context(), group)
				if e != nil {
					http.Error(w, e.Error(), 400)
					return
				}
			}
			found := false
			for _, release := range releases {
				if release.Version == version {
					found = true
					toolProgressSet(group, "downloading")
					id, e := reg.installPackage(r.Context(), group, release)
					if e != nil {
						http.Error(w, e.Error(), 400)
						return
					}
					toolProgressSet(group, "done")
					next[group] = id
					break
				}
			}
			if !found {
				http.Error(w, "Selected stable release is no longer in the provider catalog", 400)
				return
			}
		}
		if e = reg.switchSelectionIfCurrent(next, currentPackageToken); e != nil {
			http.Error(w, "Verified packages were kept, but the profile was not changed. "+e.Error(), 409)
			return
		}
		if wantMpv {
			if e := installMpv(r.Context(), q.MpvVersion, q.Update, false); e != nil {
				progressErr = e.Error()
				http.Error(w, e.Error(), 400)
				return
			}
		}
		progressErr = ""
		jsonOut(w, map[string]interface{}{"ok": true})
	case "mpv-install":
		if (runtime.GOOS != "windows" || runtime.GOARCH != "amd64") && runtime.GOOS != "darwin" {
			http.Error(w, "Managed releases currently target Windows x64", 400)
			return
		}
		if !a.toolApplyMu.TryLock() {
			http.Error(w, "Another external-tools change is in progress", 409)
			return
		}
		defer a.toolApplyMu.Unlock()
		if e := installMpv(r.Context(), q.MpvVersion, q.Update, q.Append); e != nil {
			toolProgressEnd(e.Error())
			http.Error(w, e.Error(), 400)
			return
		}
		toolProgressEnd("")
		jsonOut(w, map[string]interface{}{"ok": true})
	case "releases":
		id := q.ID
		if runtime.GOOS == "darwin" && id == "mpv" {
			id = "mpv-mac" // the only tool Sail installs on macOS so far
		} else if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
			http.Error(w, "Managed releases currently target Windows x64", 400)
			return
		}
		rs, e := fetchToolReleases(r.Context(), id)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]interface{}{"releases": rs})
	default:
		http.Error(w, "Unknown tool action", 400)
	}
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
