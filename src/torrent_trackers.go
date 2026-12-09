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
	peers    []torrent.PeerInfo // what the tracker answered with, for a torrent that has no peer at all
	msg      string
	detail   string
}

// defaultAnnouncePeerID is what a check announces as before the torrent client is running.
var defaultAnnouncePeerID = func() (id [20]byte) {
	copy(id[:], "-SL0001-announce0000")
	return
}()

// announceIdentity is what Sail's own tracker check announces as: the client's real peer id and listen
// port, set when the client starts. A check that announces a made-up peer id on port 6881 is a peer the
// tracker has never seen, and a tracker that does not keep it answers it with nothing - which is how a
// working download and a wall of red rows can be true at the same time.
var announceIdentity = struct {
	sync.RWMutex
	port   uint16
	peerID [20]byte
}{port: 6881, peerID: defaultAnnouncePeerID}

// setAnnounceIdentity records the client's own peer id and listen port for Sail's tracker checks.
func setAnnounceIdentity(port int, id [20]byte) {
	announceIdentity.Lock()
	defer announceIdentity.Unlock()
	if port > 0 && port <= 65535 {
		announceIdentity.port = uint16(port)
	}
	if id != ([20]byte{}) {
		announceIdentity.peerID = id
	}
}

func announcePort() uint16 {
	announceIdentity.RLock()
	defer announceIdentity.RUnlock()
	return announceIdentity.port
}

func announcePeerID() [20]byte {
	announceIdentity.RLock()
	defer announceIdentity.RUnlock()
	return announceIdentity.peerID
}

// probeEvery is how long one tracker's last check stands before it is asked again. A tracker that
// answered is checked again a minute later; one that failed is left alone for ten minutes, so a list
// full of dead addresses is not dialled and logged every minute for nothing. While the torrent has no
// peer connection at all that trade is the wrong way round: a failure from before the connection came
// back would keep the whole tab red and hide a torrent that is downloading, so it is retried like a
// working one.
func probeEvery(p *trackerProbe, noPeers bool) time.Duration {
	if p == nil || p.ok || noPeers {
		return time.Minute
	}
	return 10 * time.Minute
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
	if err != nil || p.Host == "" {
		return false
	}
	return !unreachableTracker(p.Hostname())
}

// unreachableTracker reports an address that cannot answer on the ordinary internet: the I2P and Tor
// namespaces only resolve inside those networks, so announcing to them wastes a probe slot and fills
// the tab with a failure that says nothing about the user's connection.
func unreachableTracker(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	return strings.HasSuffix(h, ".onion") || strings.HasSuffix(h, ".i2p") || strings.HasSuffix(h, ".i2p.rocks")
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
	noPeers := t.Stats().ActivePeers == 0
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
		every := probeEvery(p, noPeers)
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
			go probeTracker(k, u, t.InfoHash(), t.Length()-t.BytesCompleted(), e.localMode(), announcePort(), announcePeerID())
		}
		out = append(out, ti)
	}
	return out
}

func (e *torrentEngine) localMode() bool { return e.local }

// probeSlots caps how many tracker checks run at once. One torrent can carry a hundred addresses once the
// public list is applied, and asking all of them in the same instant is a burst of sockets and name lookups
// that the rest of the app has to share.
var probeSlots = make(chan struct{}, 8)

func probeTracker(key, u string, ih [20]byte, left int64, local bool, port uint16, peerID [20]byte) {
	probeSlots <- struct{}{}
	defer func() { <-probeSlots }()
	res := &trackerProbe{at: time.Now()}
	if local {
		res.msg = "Disabled"
	} else {
		seeds, leechers, peers, _, err := announceOnce(u, ih, left, port, peerID)
		if err != nil {
			res.msg, res.detail = friendlyTrackerErr(err), shortErr(err)
		} else {
			res.ok, res.seeds, res.leechers, res.peers = true, seeds, leechers, peers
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
	// A name that does not exist and a machine that cannot look names up both arrive as "lookup ...".
	// They are different problems for the reader, so the network one is caught first.
	case has("network is unreachable", "temporary failure in name resolution", "server misbehaving", "network is down", "no route to host"):
		return "No internet connection"
	case has("no such host", "nodename nor servname", "name or service not known"):
		return "Address not found"
	case has("lookup ", "dns"):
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

// ResetTrackerProbes forgets the last check of one torrent's trackers, or of every torrent when hash is
// empty, so the next look at the Trackers tab asks them again now instead of showing a failure from up to
// ten minutes ago as if it were the current state.
func (e *torrentEngine) ResetTrackerProbes(hash string) {
	trackerProbes.Lock()
	defer trackerProbes.Unlock()
	for k := range trackerProbes.m {
		if hash == "" || strings.HasPrefix(k, hash+" ") {
			delete(trackerProbes.m, k)
		}
	}
}

// probePeers is what the last successful check of this torrent's trackers reported, ready to hand to the
// torrent. A torrent with no connections has no other way to learn a peer: the library's own announce
// retry backs off to half an hour, and re-adding the tracker addresses it already has changes nothing.
func probePeers(t *torrent.Torrent, max int) []torrent.PeerInfo {
	if t == nil || t.Info() == nil || max <= 0 {
		return nil
	}
	ih := t.InfoHash().HexString()
	seen := map[string]bool{}
	var out []torrent.PeerInfo
	trackerProbes.Lock()
	defer trackerProbes.Unlock()
	for _, u := range trackerList(t) {
		p := trackerProbes.m[ih+" "+u]
		if p == nil || p.busy || !p.ok {
			continue
		}
		for _, pi := range p.peers {
			k := pi.Addr.String()
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, pi)
			if len(out) >= max {
				return out
			}
		}
	}
	return out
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
