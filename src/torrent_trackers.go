package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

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
	_, reason := normalizeTrackerURL(u)
	return reason == ""
}

// trackerRejection is one pasted token Sail could not use, with the reason in plain words. The Add/Set
// trackers API returns these so the window can say what was skipped instead of one blanket
// "no valid tracker address" for a list that was mostly fine.
type trackerRejection struct {
	Input  string `json:"input"`
	Reason string `json:"reason"`
}

// trackerParseResult is the outcome of reading a pasted tracker list: what was accepted (cleaned,
// repaired and de-duplicated) and what was rejected, token by token.
type trackerParseResult struct {
	Accepted []string           `json:"accepted"`
	Rejected []trackerRejection `json:"rejected"`
}

// normalizeTrackerURL cleans and validates one tracker address. It returns the address to hand to the
// engine (scheme and host lower-cased, a missing path repaired to /announce) or a rejection reason.
// ws/wss are accepted: public lists carry WebTorrent trackers, and refusing them used to make Save fail
// for the whole list because one existing entry was a ws:// address.
func normalizeTrackerURL(raw string) (string, string) {
	s := cleanTrackerToken(raw)
	if s == "" {
		return "", "empty"
	}
	// A token copied with a list marker or label in front ("- udp://...", "1. udp://..." after the
	// separator split, or "[udp://...](udp://...)") still carries the address: take it from the scheme.
	if i := trackerSchemeIndex(s); i > 0 {
		s = cleanTrackerToken(s[i:])
	}
	p, err := url.Parse(s)
	if err != nil {
		return "", "not a valid address"
	}
	scheme := strings.ToLower(p.Scheme)
	switch scheme {
	case "udp", "http", "https", "ws", "wss":
	default:
		if scheme == "" {
			return "", "missing udp://, http://, https://, ws:// or wss://"
		}
		return "", fmt.Sprintf("scheme %q is not a tracker scheme", scheme)
	}
	host := p.Hostname()
	if host == "" {
		return "", "missing host"
	}
	if strings.ContainsAny(host, " \t") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, "..") {
		return "", "invalid host"
	}
	if ip := net.ParseIP(host); ip == nil && host != "localhost" && !strings.Contains(host, ".") {
		return "", "host has no domain"
	}
	if unreachableTracker(host) {
		return "", "only reachable inside Tor/I2P, not the ordinary internet"
	}
	if deadTrackerHost(host) {
		return "", "this tracker no longer exists"
	}
	if port := p.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", "invalid port"
		}
	} else if strings.HasSuffix(p.Host, ":") {
		return "", "invalid port"
	}
	p.Scheme = scheme
	p.Host = strings.ToLower(p.Host)
	p.Fragment = ""
	if p.Path == "" || p.Path == "/" {
		p.Path = "/announce"
	}
	return p.String(), ""
}

// cleanTrackerToken strips the wrapping a pasted list carries: quotes, backticks, angle/square/round
// brackets and trailing list punctuation, repeatedly, so "'[udp://h:1/announce]'," reads as the address.
func cleanTrackerToken(s string) string {
	s = strings.TrimSpace(s)
	for len(s) > 0 {
		before := s
		s = strings.Trim(s, " \t\r\n\"'`<>[](){}")
		s = strings.TrimRight(s, ",;")
		// A sentence/list full stop after the address, but never the dot of a host with no path
		// repair yet ("udp://tracker.example." is a valid FQDN root dot; keep it simple and only
		// strip a trailing dot when a path follows the host).
		if strings.HasSuffix(s, ".") && strings.Contains(s, "/announce.") {
			s = strings.TrimSuffix(s, ".")
		}
		if s == before {
			break
		}
	}
	return s
}

// trackerSchemeIndex is where a tracker scheme starts inside a token, or -1.
func trackerSchemeIndex(s string) int {
	l := strings.ToLower(s)
	best := -1
	for _, scheme := range []string{"udp://", "https://", "http://", "wss://", "ws://"} {
		if i := strings.Index(l, scheme); i >= 0 && (best < 0 || i < best) {
			best = i
		}
	}
	return best
}

// parseTrackerInput reads a pasted tracker list the way lists on the internet actually look: entries
// separated by newlines, blank lines, commas, semicolons or spaces, optionally quoted or bracketed.
// Each input string may itself be the whole pasted blob. Duplicates (including ones already in
// existing, when given) are reported as rejected rather than silently dropped, and one bad entry never
// poisons the rest of the list.
func parseTrackerInput(inputs []string, existing []string) trackerParseResult {
	out := trackerParseResult{Accepted: []string{}, Rejected: []trackerRejection{}}
	seen := map[string]bool{}
	for _, u := range existing {
		if n, reason := normalizeTrackerURL(u); reason == "" {
			seen[strings.ToLower(n)] = true
		} else {
			seen[strings.ToLower(strings.TrimSpace(u))] = true
		}
	}
	for _, input := range inputs {
		tokens := strings.FieldsFunc(input, func(r rune) bool {
			return unicode.IsSpace(r) || r == ',' || r == ';'
		})
		for _, tok := range tokens {
			cleaned := cleanTrackerToken(tok)
			if cleaned == "" {
				continue
			}
			// Comment markers and list bullets on their own are not addresses; skip them quietly
			// instead of reporting the paste as partly invalid.
			if cleaned == "-" || cleaned == "*" || cleaned == "#" || strings.HasPrefix(cleaned, "#") && trackerSchemeIndex(cleaned) < 0 {
				continue
			}
			addr, reason := normalizeTrackerURL(cleaned)
			if reason != "" {
				out.Rejected = append(out.Rejected, trackerRejection{Input: cleaned, Reason: reason})
				continue
			}
			key := strings.ToLower(addr)
			if seen[key] {
				out.Rejected = append(out.Rejected, trackerRejection{Input: cleaned, Reason: "duplicate or already in the list"})
				continue
			}
			seen[key] = true
			out.Accepted = append(out.Accepted, addr)
		}
	}
	return out
}

// trackerInputHasTokens reports whether the user actually pasted anything (vs an empty box, which for
// Set means "remove all" and for Add means nothing to do).
func trackerInputHasTokens(inputs []string) bool {
	for _, input := range inputs {
		if strings.Trim(input, " \t\r\n,;") != "" {
			return true
		}
	}
	return false
}

// unreachableTracker reports an address that cannot answer on the ordinary internet: the I2P and Tor
// namespaces only resolve inside those networks, so announcing to them wastes a probe slot and fills
// the tab with a failure that says nothing about the user's connection.
func unreachableTracker(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	return strings.HasSuffix(h, ".onion") || strings.HasSuffix(h, ".i2p") || strings.HasSuffix(h, ".i2p.rocks")
}

// announceableTracker reports whether Sail's own announce can ask this tracker. ws/wss trackers are
// WebTorrent signalling servers: the torrent library announces to them itself, and Sail's UDP/HTTP
// announce would only record a bogus failure for a working address.
func announceableTracker(u string) bool {
	l := strings.ToLower(strings.TrimSpace(u))
	return validTrackerURL(u) && !strings.HasPrefix(l, "ws://") && !strings.HasPrefix(l, "wss://")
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
		if !validTrackerURL(u) {
			// Dead-on-arrival addresses a torrent file carries (Tor/I2P names, junk schemes) are
			// named once instead of being dialled and logged on every check.
			ti.Message = "Not reachable from the ordinary internet"
			out = append(out, ti)
			continue
		}
		if !announceableTracker(u) {
			ti.Message = "WebTorrent tracker"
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
	_, err := e.SetTrackersReport(hash, urls)
	return err
}

// SetTrackersReport is SetTrackers with the accepted/rejected breakdown. The input may be a pasted
// blob (newlines/commas/semicolons/spaces, quotes, brackets) in one string or a list of addresses.
// Entries that are usable are applied even when others are not: a torrent whose own list carries a
// ws:// or Tor/I2P address used to make every Save fail with "no valid tracker address", so trackers
// pasted from the internet could never be added at all. Only a paste with nothing usable in it is an
// error, and then the old list is left untouched. An empty input still means remove all.
func (e *torrentEngine) SetTrackersReport(hash string, urls []string) (trackerParseResult, error) {
	res := parseTrackerInput(urls, nil)
	e.mu.Lock()
	t := e.find(hash)
	if t == nil {
		e.mu.Unlock()
		return res, errors.New("torrent not found")
	}
	if trackerInputHasTokens(urls) && len(res.Accepted) == 0 {
		e.mu.Unlock()
		return res, errors.New("no valid tracker address")
	}
	var tiers [][]string
	for _, u := range res.Accepted {
		tiers = append(tiers, []string{u})
	}
	t.ModifyTrackers(tiers)
	e.persistLocked()
	e.mu.Unlock()
	e.ResetTrackerProbes(hash)
	if len(res.Accepted) > 0 {
		// Actually ask the new trackers now; adding addresses the library already knows (or new
		// ones whose first announce is backed off) must not wait for its schedule.
		e.recoverPeersAsync(hash, "trackers set", true)
	}
	sailLogC("TORRENT", "trackers set for %s: %d accepted, %d rejected", hash, len(res.Accepted), len(res.Rejected))
	return res, nil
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
	out := parseTrackerInput([]string{string(b)}, nil).Accepted
	if len(out) > 200 {
		out = out[:200]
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

// deadTrackerHost names public trackers whose domains are gone (NXDOMAIN in live logs), so pasted
// lists and the public list stop wasting announce slots on them.
func deadTrackerHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	switch h {
	case "9.rarbg.com", "9.rarbg.me", "9.rarbg.to", "tracker.pirateparty.gr",
		"exodus.desync.com", "open.demonii.com", "tracker.tiny-vps.com", "tracker.torrent.eu.org":
		return true
	}
	return false
}
