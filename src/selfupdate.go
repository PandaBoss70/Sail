package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// About > Check for updates. It reads the public releases of the Sail repository when the user asks, and downloads the
// package only when the user confirms. The file is checked against the SHA-256 that GitHub records for the asset and,
// when the release has a SHA256SUMS.txt, against that list too. Nothing is installed, extracted or started: the user
// extracts the verified ZIP into a new folder, as for a first install.

const sailRepo = "PandaBoss70/Sail"
const maxUpdateSize = 1 << 30

var sailTagPattern = regexp.MustCompile(`^v([0-9]+)\.([0-9]+)\.([0-9]+)(-beta(?:\.([0-9]+))?)?$`)
var sailZipAssetPattern = regexp.MustCompile(`^Sail-[0-9A-Za-z.\-]+-Portable\.zip$`)
var sailDmgAssetPattern = regexp.MustCompile(`^Sail-[0-9A-Za-z.\-]+-mac\.dmg$`)

// sailAssetPatternFor names the package a release carries for an operating system: the portable ZIP, or the DMG on macOS.
func sailAssetPatternFor(goos string) *regexp.Regexp {
	if goos == "darwin" {
		return sailDmgAssetPattern
	}
	return sailZipAssetPattern
}

// sailCanInstallUpdate is false on macOS: the app is replaced by the user from the DMG, so the update check offers the
// release page only and Sail never downloads or installs a package there.
func sailCanInstallUpdate(goos string) bool { return goos != "darwin" }

type SailRelease struct {
	Tag     string `json:"tag"`
	Version string `json:"version"`
	Page    string `json:"page"`
	Asset   string `json:"asset"`
	URL     string `json:"-"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	Notes   string `json:"notes"`
	Sums    string `json:"-"`
	SumsURL string `json:"-"`
}

type sailProviderRelease struct {
	Tag        string `json:"tag_name"`
	Page       string `json:"html_url"`
	Draft      bool
	Prerelease bool
	Body       string `json:"body"`
	Assets     []toolReleaseAsset
}

// sailTagParts returns major, minor, patch and build (0 for a final release; a beta build counts as lower than none).
func sailTagParts(tag string) (v [4]int, ok bool) {
	m := sailTagPattern.FindStringSubmatch(tag)
	if m == nil {
		return v, false
	}
	for i := 1; i <= 3; i++ {
		v[i-1], _ = strconv.Atoi(m[i])
	}
	switch {
	case m[4] == "":
		v[3] = 1 << 20 // a final release is newer than any beta of the same version
	case m[5] == "":
		v[3] = 1 // v0.8.1-beta is the first package of 0.8.1 Beta
	default:
		v[3], _ = strconv.Atoi(m[5])
	}
	return v, true
}

func currentSailParts() [4]int {
	p := strings.Split(baseVersion, ".")
	var v [4]int
	for i := 0; i < 3 && i < len(p); i++ {
		v[i], _ = strconv.Atoi(p[i])
	}
	v[3] = buildNumber
	return v
}

func sailPartsNewer(a, b [4]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func trustedSailAssetURL(raw, tag string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Host == "github.com" && u.User == nil && u.RawQuery == "" && u.Fragment == "" &&
		!strings.Contains(u.EscapedPath(), "%") && strings.HasPrefix(u.Path, "/"+sailRepo+"/releases/download/"+tag+"/") &&
		!strings.Contains(strings.TrimPrefix(u.Path, "/"+sailRepo+"/releases/download/"+tag+"/"), "/")
}

// selectSailRelease returns the newest published release (draft releases are ignored) that carries a portable ZIP
// whose SHA-256 GitHub records, and whether it is newer than this build.
func selectSailRelease(raw []sailProviderRelease) (SailRelease, bool, bool) {
	return selectSailReleaseFor(raw, runtime.GOOS)
}

func selectSailReleaseFor(raw []sailProviderRelease, goos string) (SailRelease, bool, bool) {
	pattern := sailAssetPatternFor(goos)
	var best SailRelease
	var bestParts [4]int
	found := false
	for _, r := range raw {
		parts, ok := sailTagParts(r.Tag)
		if r.Draft || !ok || !strings.HasPrefix(r.Page, "https://github.com/"+sailRepo+"/releases/") {
			continue
		}
		rel := SailRelease{Tag: r.Tag, Version: strings.TrimPrefix(r.Tag, "v"), Page: r.Page, Notes: sailNotesText(r.Body)}
		for _, a := range r.Assets {
			if a.Name == "SHA256SUMS.txt" && trustedSailAssetURL(a.URL, r.Tag) && a.Size > 0 && a.Size <= 16384 {
				rel.SumsURL = a.URL
			}
			digest := strings.TrimPrefix(a.Digest, "sha256:")
			b, e := hex.DecodeString(digest)
			if pattern.MatchString(a.Name) && trustedSailAssetURL(a.URL, r.Tag) && strings.HasPrefix(a.Digest, "sha256:") && e == nil && len(b) == 32 && a.Size > 0 && a.Size <= maxUpdateSize {
				rel.Asset, rel.URL, rel.SHA256, rel.Size = a.Name, a.URL, digest, a.Size
			}
		}
		if rel.Asset == "" {
			continue
		}
		if !found || sailPartsNewer(parts, bestParts) {
			best, bestParts, found = rel, parts, true
		}
	}
	if !found {
		return SailRelease{}, false, false
	}
	return best, sailPartsNewer(bestParts, currentSailParts()), true
}

func fetchSailReleases(ctx context.Context) ([]sailProviderRelease, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/"+sailRepo+"/releases?per_page=15", nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "Sail-Update-Check")
	req.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || r.URL.Host != "api.github.com" || len(via) > 3 {
			return errors.New("Untrusted update catalog redirect")
		}
		return nil
	}}
	resp, e := client.Do(req)
	if e != nil {
		return nil, errors.New("Could not reach GitHub to check for updates. Check your internet connection and try again.")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 403 || resp.StatusCode == 429 {
		return nil, errors.New("GitHub is limiting update checks right now. Try again in a few minutes.")
	}
	if resp.StatusCode != 200 {
		return nil, errors.New("The Sail release list is not available right now. Try again later.")
	}
	var raw []sailProviderRelease
	if e = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&raw); e != nil {
		return nil, errors.New("The release list could not be read. Try again later.")
	}
	return raw, nil
}

func sailGet(ctx context.Context, raw, tag string, timeout time.Duration) (*http.Response, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "Sail-Update-Check")
	req.Header.Set("Accept-Encoding", "identity")
	client := &http.Client{Timeout: timeout, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 5 || !trustedToolDownloadRedirect(next.URL.String()) || next.URL.Host == "github.com" && !trustedSailAssetURL(next.URL.String(), tag) {
			return errors.New("Untrusted update download redirect")
		}
		return nil
	}}
	resp, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, errors.New("The update download failed.")
	}
	if enc := resp.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		resp.Body.Close()
		return nil, errors.New("The update download failed.")
	}
	return resp, nil
}

// sumsLineFor finds the hash listed for name in a SHA256SUMS.txt body.
func sumsLineFor(body, name string) string {
	for _, line := range strings.Split(body, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return strings.ToLower(f[0])
		}
	}
	return ""
}

// saveVerifiedUpdate writes the stream to destination (new file only) and removes it unless it has exactly the
// expected size and SHA-256.
func saveVerifiedUpdate(r io.Reader, destination string, size int64, want string, progress func(int64)) error {
	f, e := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			os.Remove(destination)
		}
	}()
	h := sha256.New()
	buf := make([]byte, 256<<10)
	var n int64
	lr := io.LimitReader(r, size+1)
	for {
		k, re := lr.Read(buf)
		if k > 0 {
			n += int64(k)
			h.Write(buf[:k])
			if _, we := f.Write(buf[:k]); we != nil {
				return we
			}
			if progress != nil {
				progress(n)
			}
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			return re
		}
	}
	if n != size {
		return errors.New("The downloaded update has the wrong size. It was deleted.")
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return errors.New("The downloaded update does not match its published checksum. It was deleted.")
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	ok = true
	return nil
}

type SailUpdateStatus struct {
	Running bool   `json:"running"`
	Done    int64  `json:"done"`
	Total   int64  `json:"total"`
	Error   string `json:"error"`
	Path    string `json:"path"`
	Folder  string `json:"folder"`
	Tag     string `json:"tag"`
	cancel  context.CancelFunc
}

var sailUpdate = struct {
	sync.Mutex
	Checked   SailRelease
	CheckedAt time.Time
	Status    SailUpdateStatus
}{}

func (a *App) sailUpdateAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Sail") != "1" {
		http.Error(w, "Forbidden", 403)
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+a.host {
		http.Error(w, "Forbidden", 403)
		return
	}
	var q struct {
		Action, Tag string
		Auto        bool
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&q) != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	switch q.Action {
	case "check":
		if q.Auto && !a.updaterAutoDue() {
			jsonOut(w, map[string]interface{}{"skipped": true})
			return
		}
		raw, e := fetchSailReleases(r.Context())
		if q.Auto {
			if e != nil {
				sailLogC("UPDATER", "automatic check failed quietly: %v", e)
				jsonOut(w, map[string]interface{}{"skipped": true})
				return
			}
			sailLogC("UPDATER", "automatic check at start finished")
		}
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		rel, newer, ok := selectSailRelease(raw)
		newestTag, newestNewer, anyRelease := newestPublishedSailTag(raw)
		if !ok {
			// Nothing to download. Say which of the two cases it is.
			outcome := "none"
			if anyRelease {
				outcome = "nopackage"
			}
			jsonOut(w, map[string]interface{}{"current": fullVersion(), "newer": false, "outcome": outcome, "pendingVersion": strings.TrimPrefix(newestTag, "v"), "pendingNewer": newestNewer})
			return
		}
		sailUpdate.Lock()
		sailUpdate.Checked, sailUpdate.CheckedAt = rel, time.Now()
		sailUpdate.Unlock()
		outcome := "current"
		if newer {
			outcome = "newer"
		} else if newestNewer && newestTag != rel.Tag {
			// A newer release exists, but its package is missing or cannot be verified yet.
			outcome = "pending"
		}
		jsonOut(w, map[string]interface{}{"current": fullVersion(), "latest": rel, "newer": newer, "outcome": outcome, "pendingVersion": strings.TrimPrefix(newestTag, "v"), "releaseOnly": !sailCanInstallUpdate(runtime.GOOS)})
	case "open-release":
		sailUpdate.Lock()
		page := sailUpdate.Checked.Page
		sailUpdate.Unlock()
		if !strings.HasPrefix(page, "https://github.com/"+sailRepo+"/releases/") {
			http.Error(w, "Check for updates first.", 400)
			return
		}
		if e := openBrowser(page); e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "download":
		if !sailCanInstallUpdate(runtime.GOOS) {
			http.Error(w, "Sail updates on this Mac from the release page.", 400)
			return
		}
		sailUpdate.Lock()
		rel := sailUpdate.Checked
		fresh := time.Since(sailUpdate.CheckedAt) < 30*time.Minute
		if sailUpdate.Status.Running {
			sailUpdate.Unlock()
			http.Error(w, "An update is already downloading.", 400)
			return
		}
		if rel.Tag == "" || rel.Tag != q.Tag || !fresh {
			sailUpdate.Unlock()
			http.Error(w, "Check for updates again before downloading.", 400)
			return
		}
		folder := filepath.Join(a.dir, "updates", rel.Tag)
		ctx, cancel := context.WithCancel(context.Background())
		sailUpdate.Status = SailUpdateStatus{Running: true, Total: rel.Size, Folder: folder, Tag: rel.Tag, cancel: cancel}
		sailUpdate.Unlock()
		go a.sailUpdateDownload(ctx, rel, folder)
		jsonOut(w, map[string]bool{"ok": true})
	case "status":
		sailUpdate.Lock()
		s := sailUpdate.Status
		sailUpdate.Unlock()
		jsonOut(w, s)
	case "cancel":
		sailUpdate.Lock()
		if sailUpdate.Status.cancel != nil {
			sailUpdate.Status.cancel()
		}
		sailUpdate.Unlock()
		jsonOut(w, map[string]bool{"ok": true})
	case "notice":
		jsonOut(w, map[string]interface{}{"notice": updaterNotice})
	case "install":
		if !sailCanInstallUpdate(runtime.GOOS) {
			http.Error(w, "Sail updates on this Mac from the release page.", 400)
			return
		}
		token, e := a.updaterInstall(q.Tag)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]interface{}{"ok": true, "token": token})
		go func() {
			time.Sleep(700 * time.Millisecond)
			sailLogC("UPDATER", "Sail closes now for the update")
			os.Exit(0)
		}()
	case "open-creator":
		// Fixed address, nothing from the request is used.
		if e := openBrowser("https://github.com/" + strings.SplitN(sailRepo, "/", 2)[0]); e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "open-folder":
		sailUpdate.Lock()
		folder := sailUpdate.Status.Folder
		sailUpdate.Unlock()
		if folder == "" || filepath.Dir(filepath.Dir(folder)) != filepath.Clean(a.dir) {
			http.Error(w, "No update has been downloaded.", 400)
			return
		}
		if e := openFolder(folder); e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	default:
		http.Error(w, "Unknown update action", 400)
	}
}

const updateDownloadErrorText = "The update could not be downloaded. Check your internet connection and try again."

// sailNetworkError reports errors that come from the network layer (timeouts, resets, DNS, TLS, cut connections). They carry
// technical text that is only useful in the log.
func sailNetworkError(e error) bool {
	var ue *url.Error
	var ne net.Error
	var oe *net.OpError
	return errors.As(e, &ue) || errors.As(e, &ne) || errors.As(e, &oe) || errors.Is(e, io.ErrUnexpectedEOF) || errors.Is(e, io.EOF) || errors.Is(e, context.DeadlineExceeded)
}

func (a *App) sailUpdateDownload(parent context.Context, rel SailRelease, folder string) {
	// A connection that stops sending for a while fails the download instead of hanging until the overall limit.
	ctx, cancelStall := context.WithCancel(parent)
	defer cancelStall()
	var stalled atomic.Bool
	idle := time.AfterFunc(45*time.Second, func() { stalled.Store(true); cancelStall() })
	defer idle.Stop()
	fail := func(e error) {
		sailUpdate.Lock()
		sailUpdate.Status.Running = false
		if parent.Err() != nil {
			sailUpdate.Status.Error = "Stopped."
		} else if stalled.Load() || sailNetworkError(e) {
			sailUpdate.Status.Error = updateDownloadErrorText
		} else {
			sailUpdate.Status.Error = e.Error()
		}
		sailUpdate.Unlock()
		sailLogC("UPDATER", "update: download of %s failed: %v", rel.Tag, e)
	}
	if e := os.MkdirAll(folder, 0700); e != nil {
		fail(e)
		return
	}
	want := rel.SHA256
	if rel.SumsURL != "" {
		resp, e := sailGet(ctx, rel.SumsURL, rel.Tag, time.Minute)
		if e != nil {
			fail(e)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 16385))
		resp.Body.Close()
		idle.Reset(45 * time.Second)
		if listed := sumsLineFor(string(body), rel.Asset); listed != "" && listed != want {
			fail(errors.New("The checksum list and the release record disagree about this update. Nothing was downloaded."))
			return
		}
	}
	dest := filepath.Join(folder, rel.Asset)
	if st, e := os.Stat(dest); e == nil && st.Size() == rel.Size {
		if f, e := os.Open(dest); e == nil {
			h := sha256.New()
			_, ce := io.Copy(h, f)
			f.Close()
			if ce == nil && hex.EncodeToString(h.Sum(nil)) == want {
				sailUpdate.Lock()
				sailUpdate.Status.Running, sailUpdate.Status.Done, sailUpdate.Status.Path = false, rel.Size, dest
				sailUpdate.Unlock()
				return
			}
		}
	}
	os.Remove(dest)
	resp, e := sailGet(ctx, rel.URL, rel.Tag, 30*time.Minute)
	if e != nil {
		fail(e)
		return
	}
	defer resp.Body.Close()
	idle.Reset(45 * time.Second)
	if resp.ContentLength > 0 && resp.ContentLength != rel.Size {
		fail(errors.New("The update package size changed. Nothing was kept."))
		return
	}
	e = saveVerifiedUpdate(resp.Body, dest, rel.Size, want, func(n int64) {
		idle.Reset(45 * time.Second)
		sailUpdate.Lock()
		sailUpdate.Status.Done = n
		sailUpdate.Unlock()
	})
	if e == nil && ctx.Err() != nil {
		os.Remove(dest)
		e = ctx.Err()
	}
	if e != nil {
		os.Remove(dest)
	}
	if e != nil {
		fail(e)
		return
	}
	sailLogC("UPDATER", "update: %s downloaded and verified (%s)", rel.Tag, fmt.Sprint(rel.Size))
	sailUpdate.Lock()
	sailUpdate.Status.Running, sailUpdate.Status.Done, sailUpdate.Status.Path = false, rel.Size, dest
	sailUpdate.Unlock()
}

// newestPublishedSailTag returns the newest non-draft release tag whether or not it carries a package, whether that tag is
// newer than this build, and whether any such release exists.
func newestPublishedSailTag(raw []sailProviderRelease) (string, bool, bool) {
	best, bestParts, found := "", [4]int{}, false
	for _, r := range raw {
		parts, ok := sailTagParts(r.Tag)
		if r.Draft || !ok || !strings.HasPrefix(r.Page, "https://github.com/"+sailRepo+"/releases/") {
			continue
		}
		if !found || sailPartsNewer(parts, bestParts) {
			best, bestParts, found = r.Tag, parts, true
		}
	}
	return best, found && sailPartsNewer(bestParts, currentSailParts()), found
}

var (
	notesLinkRe  = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	notesBoldRe  = regexp.MustCompile("(\\*\\*|__|`)")
	notesHeadRe  = regexp.MustCompile(`^\s{0,3}#{1,6}\s*`)
	notesBulletR = regexp.MustCompile(`^(\s*)[-*+]\s+`)
)

// sailNotesText turns a GitHub release body (markdown) into plain text for the update dialog. It is shown with textContent,
// never as HTML. Links keep their text only, headings and bold markers are removed, and the length is capped.
func sailNotesText(body string) string {
	body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
	var out []string
	blank := false
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "<") {
			continue
		}
		line = notesLinkRe.ReplaceAllString(line, "$1")
		line = notesBoldRe.ReplaceAllString(line, "")
		line = notesHeadRe.ReplaceAllString(line, "")
		line = notesBulletR.ReplaceAllString(line, "$1- ")
		line = strings.TrimRight(line, " \t")
		if strings.TrimSpace(line) == "" {
			if blank || len(out) == 0 {
				continue
			}
			blank = true
		} else {
			blank = false
		}
		out = append(out, line)
	}
	text := strings.TrimSpace(strings.Join(out, "\n"))
	if r := []rune(text); len(r) > 3000 {
		text = string(r[:3000]) + "..."
	}
	return text
}
