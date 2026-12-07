package main

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
)

// trackerProbe is the last check of one tracker address.
type trackerProbe struct {
	at       time.Time
	busy     bool
	ok       bool
	seeds    int
	leechers int
	msg      string
	detail   string
}

var trackerProbes = struct {
	sync.Mutex
	m map[string]*trackerProbe
}{m: map[string]*trackerProbe{}}

func validTrackerURL(u string) bool {
	l := strings.ToLower(strings.TrimSpace(u))
	if !(strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "udp://")) {
		return false
	}
	p, err := url.Parse(strings.TrimSpace(u))
	return err == nil && p.Host != ""
}

// trackerList returns every tracker address of a torrent in a flat list.
func trackerList(t *torrent.Torrent) []string {
	var out []string
	seen := map[string]bool{}
	for _, tier := range t.Metainfo().AnnounceList {
		for _, u := range tier {
			if u != "" && !seen[u] {
				seen[u] = true
				out = append(out, u)
			}
		}
	}
	return out
}

func torrentIsPrivate(t *torrent.Torrent) bool {
	i := t.Info()
	return i != nil && i.Private != nil && *i.Private
}

// trackerInfos builds the rows of the Trackers tab. A check runs in the background at most once a minute.
func (e *torrentEngine) trackerInfos(t *torrent.Torrent) []torrentTrackerInfo {
	out := []torrentTrackerInfo{}
	priv := torrentIsPrivate(t)
	for _, u := range trackerList(t) {
		k := t.InfoHash().HexString() + " " + u
		ti := torrentTrackerInfo{URL: u, Seeds: -1, Leechers: -1, Peers: -1, Message: ""}
		if priv {
			ti.Message = "Private torrent: not checked by Sail"
			ti.OK = true
			out = append(out, ti)
			continue
		}
		trackerProbes.Lock()
		p := trackerProbes.m[k]
		// A tracker that answered is checked again a minute later; one that failed is left alone for ten minutes,
		// so a list full of dead addresses does not get dialled and logged every minute for nothing.
		every := time.Minute
		if p != nil && !p.ok {
			every = 10 * time.Minute
		}
		start := p == nil || (!p.busy && time.Since(p.at) > every)
		if start {
			p = &trackerProbe{busy: true, at: time.Now()}
			trackerProbes.m[k] = p
		}
		ti.OK, ti.Seeds, ti.Leechers, ti.Message, ti.Detail = p.ok, -1, -1, p.msg, p.detail
		if !p.busy && p.ok {
			ti.Seeds, ti.Leechers = p.seeds, p.leechers
		}
		if p.busy {
			ti.Message = "Checking"
		}
		trackerProbes.Unlock()
		if start {
			go probeTracker(k, u, t.InfoHash(), t.Length()-t.BytesCompleted(), e.localMode())
		}
		out = append(out, ti)
	}
	return out
}

func (e *torrentEngine) localMode() bool { return e.local }

func probeTracker(key, u string, ih [20]byte, left int64, local bool) {
	res := &trackerProbe{at: time.Now()}
	if local {
		res.msg = "Disabled"
	} else {
		seeds, leechers, _, err := announceOnce(u, ih, left, 6881)
		if err != nil {
			res.msg, res.detail = friendlyTrackerErr(err), shortErr(err)
		} else {
			res.ok, res.seeds, res.leechers = true, seeds, leechers
		}
	}
	trackerProbes.Lock()
	trackerProbes.m[key] = res
	trackerProbes.Unlock()
}

func shortErr(err error) string {
	s := err.Error()
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// friendlyTrackerErr turns a tracker failure into one short sentence from a fixed list, so every message can be
// translated. The raw text goes into the hover detail.
func friendlyTrackerErr(err error) string {
	s := strings.ToLower(err.Error())
	has := func(w ...string) bool {
		for _, x := range w {
			if strings.Contains(s, x) {
				return true
			}
		}
		return false
	}
	switch {
	case has("deadline exceeded", "timeout", "timed out", "i/o timeout"):
		return "No response"
	case has("redirect", "status code 301", "status code 302", "status code 307", "status code 308", " 301", " 302", " 307", " 308"):
		return "Redirect not followed"
	case has("no such host", "lookup ", "dns"):
		return "Address not found"
	case has("refused"):
		return "Connection refused"
	case has("x509", "certificate", "tls:"):
		return "Certificate problem"
	case has("404", "not found"):
		return "Not found on the tracker"
	case has("status code 5", " 500", " 502", " 503", " 504", "service unavailable", "bad gateway"):
		return "Tracker server error"
	case has("unreachable", "reset by peer", "eof", "broken pipe", "no route", "connect"):
		return "Could not connect"
	}
	return "Tracker refused the request"
}

// defaultTrackerListURL is the public tracker list Sail starts with: the ngosang trackers_best list, which is
// rebuilt daily. The owner can replace it with any other https address in Settings.
const defaultTrackerListURL = "https://raw.githubusercontent.com/ngosang/trackerslist/master/trackers_best.txt"

// fallbackTrackers are the public trackers Sail adds to a magnet that carries none of its own, so peer
// discovery has somewhere to start. The addresses are the ones the shipped build used.
func fallbackTrackers() []string {
	return []string{
		"http://tracker.opentrackr.org:1337/announce",
		"http://open.tracker.cl:1337/announce",
		"http://bt1.archive.org:6969/announce",
		"https://tr.nyacat.pw:443/announce",
	}
}

// ensureFallbackTrackers gives a magnet with no tracker of its own the public trackers. A magnet that
// already carries trackers, and any private torrent, is left exactly as it is.
func ensureFallbackTrackers(t *torrent.Torrent, magnet string) {
	if t == nil || torrentIsPrivate(t) || len(trackerList(t)) > 0 {
		return
	}
	if magnet != "" && strings.Contains(magnet, "tr=") {
		return
	}
	var tier []string
	for _, u := range fallbackTrackers() {
		if validTrackerURL(u) {
			tier = append(tier, u)
		}
	}
	if len(tier) == 0 {
		return
	}
	t.AddTrackers([][]string{tier})
}

// SetTrackers replaces the tracker list of a torrent (one tracker per tier).
func (e *torrentEngine) SetTrackers(hash string, urls []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.find(hash)
	if t == nil {
		return errors.New("torrent not found")
	}
	var tiers [][]string
	seen := map[string]bool{}
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			continue
		}
		if !validTrackerURL(u) {
			return errors.New("no valid tracker address")
		}
		seen[u] = true
		tiers = append(tiers, []string{u})
	}
	t.ModifyTrackers(tiers)
	for _, u := range urls {
		trackerProbes.Lock()
		delete(trackerProbes.m, hash+" "+strings.TrimSpace(u))
		trackerProbes.Unlock()
	}
	e.persistLocked()
	return nil
}

var trackerListCache = struct {
	sync.Mutex
	url string
	at  time.Time
	v   []string
}{}

// fetchTrackerList downloads a public tracker list from the address the user typed. https only, 256 KB at most.
func fetchTrackerList(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	trackerListCache.Lock()
	if trackerListCache.url == raw && time.Since(trackerListCache.at) < 6*time.Hour {
		v := trackerListCache.v
		trackerListCache.Unlock()
		return v, nil
	}
	trackerListCache.Unlock()
	p, err := url.Parse(raw)
	if err != nil || p.Scheme != "https" || p.Host == "" {
		return nil, errors.New("The list address must start with https://")
	}
	cl := &http.Client{Timeout: 15 * time.Second}
	resp, err := cl.Get(raw)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("The list could not be downloaded")
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range strings.Fields(string(b)) {
		if validTrackerURL(f) && len(out) < 200 {
			out = append(out, f)
		}
	}
	trackerListCache.Lock()
	trackerListCache.url, trackerListCache.at, trackerListCache.v = raw, time.Now(), out
	trackerListCache.Unlock()
	return out, nil
}

// applyTrackerList adds the user's public list to a torrent, never to a private one.
func (e *torrentEngine) applyTrackerList(t *torrent.Torrent) {
	if e.listURL == nil || torrentIsPrivate(t) {
		return
	}
	go func() {
		u := e.listURL()
		if u == "" {
			return
		}
		v, err := fetchTrackerList(u)
		if err != nil || len(v) == 0 {
			return
		}
		var tiers [][]string
		for _, x := range v {
			tiers = append(tiers, []string{x})
		}
		t.AddTrackers(tiers)
	}()
}
