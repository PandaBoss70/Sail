package main

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// A saved Grabber project is only a named copy of the reviewed form values:
// start page, depth and filename filters. It stores no findings, cookies,
// credentials, headers, robots results or page content, and loading one only
// refills the form. Every scan still needs a fresh scope review and an explicit
// start, so a saved project can never scan or stage anything by itself.
type GrabberProject struct {
	ID, Name, URL string
	Depth         int
	Include       string
	Exclude       string
	Snapshot      *GrabberSnapshot `json:",omitempty"`
}

// GrabberSnapshot is an explicit local copy of the URLs a scan reported. These
// strings can carry private path content even on a public host. Findings are
// unverified candidates, not confirmed files. Complete is true only when the
// scan reported "finished-limited-scan", still bounded by its page/body limits.
type GrabberSnapshot struct {
	SavedAt  int64
	Status   string
	Complete bool
	Pages    int
	URLs     []string
}

const maxGrabberSnapshotURLs = 200

// grabberProjectView is what the list route returns: never the stored URLs.
type grabberProjectView struct {
	ID, Name, URL string
	Depth         int
	Include       string
	Exclude       string
	Snapshot      *grabberSnapshotInfo `json:",omitempty"`
}
type grabberSnapshotInfo struct {
	SavedAt  int64
	Status   string
	Complete bool
	Count    int
}

const maxGrabberProjects = 50

func validGrabberProjectName(n string) (string, bool) {
	n = strings.TrimSpace(n)
	if n == "" || utf8.RuneCountInString(n) > 80 || !utf8.ValidString(n) {
		return "", false
	}
	for _, r := range n {
		// Control and format characters (bidi overrides, zero-width) could spoof
		// the raw confirm text, so they are refused. Names are compared exactly
		// apart from case; visually similar names may coexist and no uniqueness
		// by appearance is promised.
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "", false
		}
	}
	return n, true
}

// Caller holds App.mu.
func (a *App) saveGrabberProject(name, rawURL string, depth int, include, exclude string) (GrabberProject, error) {
	bad := errors.New("Grabber project requires review")
	n, ok := validGrabberProjectName(name)
	if !ok {
		return GrabberProject{}, bad
	}
	scope, e := newGrabberScope(rawURL, depth, 50, 200)
	if e != nil {
		return GrabberProject{}, bad
	}
	if _, e = newGrabberFilter(include, exclude, 0, 0); e != nil {
		return GrabberProject{}, bad
	}
	p := GrabberProject{Name: n, URL: scope.Start, Depth: scope.Depth, Include: include, Exclude: exclude}
	next := make([]GrabberProject, 0, len(a.state.GrabberProjects)+1)
	replaced := false
	for _, old := range a.state.GrabberProjects {
		if strings.EqualFold(old.Name, n) {
			p.ID = old.ID
			if old.URL == p.URL && old.Depth == p.Depth {
				p.Snapshot = old.Snapshot
			}
			next = append(next, p)
			replaced = true
		} else {
			next = append(next, old)
		}
	}
	if !replaced {
		if len(next) >= maxGrabberProjects {
			return GrabberProject{}, errors.New("Grabber project list is full")
		}
		p.ID = randomID(8)
		next = append(next, p)
	}
	old := a.state.GrabberProjects
	a.state.GrabberProjects = next
	if e = a.save(); e != nil {
		a.state.GrabberProjects = old
		return GrabberProject{}, e
	}
	return p, nil
}

// Caller holds App.mu.
func (a *App) deleteGrabberProject(id string) error {
	next := make([]GrabberProject, 0, len(a.state.GrabberProjects))
	found := false
	for _, p := range a.state.GrabberProjects {
		if p.ID == id {
			found = true
			continue
		}
		next = append(next, p)
	}
	if !found {
		return errors.New("Grabber project requires review")
	}
	old := a.state.GrabberProjects
	a.state.GrabberProjects = next
	if e := a.save(); e != nil {
		a.state.GrabberProjects = old
		return e
	}
	return nil
}

func (a *App) grabberProjectByID(id string) int {
	for i, p := range a.state.GrabberProjects {
		if p.ID == id {
			return i
		}
	}
	return -1
}

// grabberScanFor returns the finished scan result bound to this project's exact
// scope. The scan must not be running, and its reviewed scope must equal the
// project's start page and depth, so a snapshot or comparison never mixes scans.
func (a *App) grabberScanFor(p GrabberProject, token string, now time.Time) (sailGrabberResult, error) {
	bad := errors.New("Grabber review expired or changed")
	scope, ok := a.grabber.authorizedScope(token, now)
	if !ok {
		return sailGrabberResult{}, bad
	}
	result, running, _, _, ok := a.grabber.authorizedView(token, now)
	if !ok || running {
		return sailGrabberResult{}, errors.New("Grabber scan is still running or not available")
	}
	if scope.Start != p.URL || scope.Depth != p.Depth {
		return sailGrabberResult{}, errors.New("This scan does not match the saved project start page and depth")
	}
	return result, nil
}

func uniqueGrabberURLs(links []sailGrabberLink) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(links))
	for _, l := range links {
		if !seen[l.URL] && len(out) < maxGrabberSnapshotURLs {
			seen[l.URL] = true
			out = append(out, l.URL)
		}
	}
	return out
}

// Caller holds App.mu.
func (a *App) saveGrabberSnapshot(id, token string, now time.Time) (grabberSnapshotInfo, error) {
	i := a.grabberProjectByID(id)
	if i < 0 {
		return grabberSnapshotInfo{}, errors.New("Grabber project requires review")
	}
	result, e := a.grabberScanFor(a.state.GrabberProjects[i], token, now)
	if e != nil {
		return grabberSnapshotInfo{}, e
	}
	if result.Authenticated {
		return grabberSnapshotInfo{}, errors.New("A signed-in scan cannot be saved as a snapshot")
	}
	urls := uniqueGrabberURLs(result.Links)
	if len(urls) == 0 {
		return grabberSnapshotInfo{}, errors.New("This scan has no findings to save")
	}
	snap := &GrabberSnapshot{SavedAt: now.Unix(), Status: result.Status, Complete: result.Status == "finished-limited-scan" && !result.Stopped, Pages: result.Pages, URLs: urls}
	next := append([]GrabberProject(nil), a.state.GrabberProjects...)
	next[i].Snapshot = snap
	old := a.state.GrabberProjects
	a.state.GrabberProjects = next
	if e = a.save(); e != nil {
		a.state.GrabberProjects = old
		return grabberSnapshotInfo{}, e
	}
	return grabberSnapshotInfo{snap.SavedAt, snap.Status, snap.Complete, len(snap.URLs)}, nil
}

// Caller holds App.mu.
func (a *App) clearGrabberSnapshot(id string) error {
	i := a.grabberProjectByID(id)
	if i < 0 || a.state.GrabberProjects[i].Snapshot == nil {
		return errors.New("Grabber project requires review")
	}
	next := append([]GrabberProject(nil), a.state.GrabberProjects...)
	next[i].Snapshot = nil
	old := a.state.GrabberProjects
	a.state.GrabberProjects = next
	if e := a.save(); e != nil {
		a.state.GrabberProjects = old
		return e
	}
	return nil
}

type grabberComparison struct {
	SavedAt          int64
	SnapshotComplete bool
	CurrentComplete  bool
	CurrentStatus    string
	New              []string
	// NotSeen is listed only when the current scan finished. An incomplete scan
	// cannot show that anything is gone, and even a finished one only means the
	// bounded static scan did not report it, not that it was removed.
	NotSeen       []string
	NotSeenShown  bool
	NewIsReliable bool
}

// Caller holds App.mu. Read-only: compares, never stores or stages anything.
func (a *App) compareGrabberSnapshot(id, token string, now time.Time) (grabberComparison, error) {
	i := a.grabberProjectByID(id)
	if i < 0 || a.state.GrabberProjects[i].Snapshot == nil {
		return grabberComparison{}, errors.New("Grabber project requires review")
	}
	p := a.state.GrabberProjects[i]
	result, e := a.grabberScanFor(p, token, now)
	if e != nil {
		return grabberComparison{}, e
	}
	if result.Authenticated {
		return grabberComparison{}, errors.New("A signed-in scan cannot be compared with a snapshot")
	}
	cur := uniqueGrabberURLs(result.Links)
	curSet, oldSet := map[string]bool{}, map[string]bool{}
	for _, u := range cur {
		curSet[u] = true
	}
	for _, u := range p.Snapshot.URLs {
		oldSet[u] = true
	}
	out := grabberComparison{SavedAt: p.Snapshot.SavedAt, SnapshotComplete: p.Snapshot.Complete, CurrentStatus: result.Status, CurrentComplete: result.Status == "finished-limited-scan" && !result.Stopped, New: []string{}, NotSeen: []string{}}
	out.NewIsReliable = out.SnapshotComplete && len(cur) < maxGrabberSnapshotURLs
	for _, u := range cur {
		if !oldSet[u] {
			out.New = append(out.New, u)
		}
	}
	if out.CurrentComplete {
		out.NotSeenShown = true
		for _, u := range p.Snapshot.URLs {
			if !curSet[u] {
				out.NotSeen = append(out.NotSeen, u)
			}
		}
	}
	return out, nil
}

func (a *App) grabberProjectAPI(w http.ResponseWriter, action, id, name, rawURL, include, exclude, token string, depth int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	fail := func(e error) { http.Error(w, e.Error(), 400) }
	switch action {
	case "project-save":
		p, e := a.saveGrabberProject(name, rawURL, depth, include, exclude)
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]interface{}{"Project": p.view()})
	case "project-delete":
		if e := a.deleteGrabberProject(id); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "project-snapshot-save":
		info, e := a.saveGrabberSnapshot(id, token, now)
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]interface{}{"Snapshot": info})
	case "project-snapshot-clear":
		if e := a.clearGrabberSnapshot(id); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "project-compare":
		c, e := a.compareGrabberSnapshot(id, token, now)
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, c)
	default:
		list := make([]grabberProjectView, 0, len(a.state.GrabberProjects))
		for _, p := range a.state.GrabberProjects {
			list = append(list, p.view())
		}
		jsonOut(w, map[string]interface{}{"Projects": list})
	}
}

func (p GrabberProject) view() grabberProjectView {
	v := grabberProjectView{p.ID, p.Name, p.URL, p.Depth, p.Include, p.Exclude, nil}
	if p.Snapshot != nil {
		v.Snapshot = &grabberSnapshotInfo{p.Snapshot.SavedAt, p.Snapshot.Status, p.Snapshot.Complete, len(p.Snapshot.URLs)}
	}
	return v
}
