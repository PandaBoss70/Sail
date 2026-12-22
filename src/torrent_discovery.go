package main

import (
	"context"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anacrolix/dht/v2"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/tracker"
)

// announceOutcome collects what peer discovery did while Inspect waits for a file list: how many of the
// magnet's trackers answered, how many never answered at all, and how many seeders they reported. It is the
// difference between a dead link, a blocked tracker, a blocked DHT and blocked peer traffic, which otherwise
// all look like the same silent wait.
type announceOutcome struct {
	mu       sync.Mutex
	answered int
	failed   int
	seeds    int
}

func (a *announceOutcome) record(ok bool, seeds int) {
	a.mu.Lock()
	if ok {
		a.answered++
		a.seeds += seeds
	} else {
		a.failed++
	}
	a.mu.Unlock()
}

func (a *announceOutcome) snapshot() (answered, failed, seeds int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.answered, a.failed, a.seeds
}

// How long one tracker request may take. The Trackers tab can wait for a slow tracker; the add window
// cannot, so it runs on a shorter budget and shows whatever answered inside it.
const (
	announceBudget        = 12 * time.Second
	inspectAnnounceBudget = 4 * time.Second
)

// announceNumWant is how many peers one of Sail's own tracker announces asks for. It used to be 0,
// which tells the tracker to return no peers at all: the Trackers tab could show hundreds of seeders
// while probePeers/topUpPeers had literally nobody to hand to a torrent that had lost its connections,
// and "asked its trackers for peers again" changed nothing for minutes at a time.
const announceNumWant = 50

// announceRequestFor builds Sail's own tracker announce. It announces as the real client (its peer id
// and listen port) and asks for peers, so the answer can be handed straight to the torrent.
func announceRequestFor(u string, ih [20]byte, left int64, port uint16, peerID [20]byte, ctx context.Context) tracker.Announce {
	a := tracker.Announce{TrackerUrl: u, Context: ctx}
	a.Request.InfoHash = ih
	a.Request.Left = left
	a.Request.NumWant = announceNumWant
	a.Request.Port = port
	a.Request.PeerId = peerID
	return a
}

// announceOnce asks one tracker about one torrent and reports what came back, peers included.
func announceOnce(u string, ih [20]byte, left int64, port uint16, peerID [20]byte) (seeds, leechers int, peers []torrent.PeerInfo, took time.Duration, err error) {
	return announceOnceWithin(u, ih, left, port, peerID, announceBudget)
}

// announceOnceWithin is announceOnce with an explicit deadline, for callers that cannot wait the full budget.
func announceOnceWithin(u string, ih [20]byte, left int64, port uint16, peerID [20]byte, within time.Duration) (seeds, leechers int, peers []torrent.PeerInfo, took time.Duration, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	a := announceRequestFor(u, ih, left, port, peerID, ctx)
	started := time.Now()
	r, err := a.Do()
	took = time.Since(started)
	if err != nil {
		return 0, 0, nil, took, err
	}
	return int(r.Seeders), int(r.Leechers), announcePeers(r.Peers), took, nil
}

// announcePeers turns the peer list a tracker answered with into addresses the torrent can dial. A
// torrent that has lost its peers has nothing else to go on while the library's own announce retry is
// backed off, so the list is kept instead of thrown away. A peer without a usable address is dropped.
func announcePeers(ps []tracker.Peer) []torrent.PeerInfo {
	out := make([]torrent.PeerInfo, 0, len(ps))
	for _, p := range ps {
		if p.Port <= 0 || p.Port > 65535 || len(p.IP) == 0 || p.IP.IsUnspecified() {
			continue
		}
		ip := p.IP
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
		out = append(out, torrent.PeerInfo{Addr: &net.TCPAddr{IP: ip, Port: p.Port}})
	}
	return out
}

// logTrackers asks every tracker of a torrent, one line each, so the log says which tracker was asked, what
// it answered and how long it took. It runs while Inspect waits, so it never delays the file list.
func (e *torrentEngine) logTrackers(hash string, t *torrent.Torrent, out *announceOutcome) {
	var urls []string
	for _, u := range trackerList(t) {
		if announceableTracker(u) {
			urls = append(urls, u)
		}
	}
	short := hash
	if len(short) > 12 {
		short = short[:12]
	}
	if len(urls) == 0 {
		sailLogC("TORRENT", "inspect %s: the magnet carries no tracker, so only the DHT can find peers", short)
		return
	}
	sailLogC("TORRENT", "inspect %s: asking %d tracker(s)", short, len(urls))
	left := t.Length() - t.BytesCompleted()
	port := uint16(e.listenPort())
	var wg sync.WaitGroup
	for _, u := range urls {
		wg.Add(1)
		go func(u string) {
			defer wg.Done()
			seeds, leechers, peers, took, err := announceOnceWithin(u, t.InfoHash(), left, port, announcePeerID(), inspectAnnounceBudget)
			if err != nil {
				sailLogC("TORRENT", "inspect %s: tracker %s gave no answer in %d ms: %s", short, u, took.Milliseconds(), shortErr(err))
				out.record(false, 0)
				return
			}
			// The peers in the answer go to the torrent and to the probe cache, not in the bin:
			// they are often the only addresses Sail has when Watch is pressed seconds later.
			if len(peers) > 0 {
				t.AddPeers(peers)
				e.mu.Lock()
				e.rememberPeersLocked(hash, peers)
				e.mu.Unlock()
			}
			trackerProbes.Lock()
			trackerProbes.m[hash+" "+u] = &trackerProbe{at: time.Now(), ok: true, seeds: seeds, leechers: leechers, peers: peers}
			trackerProbes.Unlock()
			sailLogC("TORRENT", "inspect %s: tracker %s answered %d seeder(s), %d leecher(s), %d peer(s) in %d ms", short, u, seeds, leechers, len(peers), took.Milliseconds())
			out.record(true, seeds)
		}(u)
	}
	wg.Wait()
}

// listenPort is the port the engine is listening on, 0 when the client is not running.
// lastListenPort is the port the engine last opened. A busy engine lock answers from it, so a state request never
// waits behind an engine that is still starting or restoring.
var lastListenPort atomic.Int64

func (e *torrentEngine) listenPort() int {
	if !e.mu.TryLock() {
		return int(lastListenPort.Load())
	}
	c := e.client
	e.mu.Unlock()
	if c == nil {
		return 0
	}
	port := c.LocalPort()
	if port > 0 {
		lastListenPort.Store(int64(port))
	}
	return port
}

// dhtNodeCount is how many DHT nodes the client knows. Zero with the DHT on means its bootstrap could not
// reach anything, which is a network block rather than a problem with the magnet.
func (e *torrentEngine) dhtNodeCount() (nodes int, known bool) {
	e.mu.Lock()
	c := e.client
	e.mu.Unlock()
	if c == nil {
		return 0, false
	}
	for _, s := range c.DhtServers() {
		if st, ok := s.Stats().(dht.ServerStats); ok {
			return st.Nodes, true
		}
	}
	return 0, false
}

// dhtStatus is the DHT part of the inspect log line.
func (e *torrentEngine) dhtStatus() string {
	nodes, known := e.dhtNodeCount()
	if !known {
		return "dht not running"
	}
	return fmt.Sprintf("dht %d node(s)", nodes)
}

// magnetNoPeerMessage names what peer discovery actually did, so the same long wait gives a different answer
// for a dead link, a blocked tracker, a blocked DHT and blocked peer traffic.
func magnetNoPeerMessage(answered, failed, seeds, dhtNodes int, dhtKnown bool) string {
	noNodes := dhtKnown && dhtNodes == 0
	switch {
	case answered == 0 && failed == 0 && noNodes:
		return "This magnet has no tracker and the DHT found no nodes, so this network is blocking peer discovery."
	case answered == 0 && failed == 0:
		return "This magnet has no tracker and the DHT found no peers for it. The link may be dead."
	case answered == 0 && noNodes:
		return "No tracker answered and the DHT found no nodes, so this network is blocking peer discovery."
	case answered == 0 && failed == 1:
		return "The magnet's tracker did not answer, and the DHT found no peers for it. The tracker may be blocked on this network."
	case answered == 0:
		return fmt.Sprintf("None of the magnet's %d trackers answered, and the DHT found no peers for it. The trackers may be blocked on this network.", failed)
	case seeds == 0:
		return "The trackers answered but report no seeders for this magnet, so the link looks dead."
	default:
		return fmt.Sprintf("The trackers report %d seeder(s) but no peer connection was made, so peer traffic looks blocked on this network.", seeds)
	}
}

// peerRecoverySummary is what one recovery attempt actually did, for the log and for tests. The old
// top-up only re-added tracker addresses the library already had (a merge, not an announce) and handed
// over peers from probes that had asked for none, so a torrent at 0 peers stayed there while the log
// claimed its trackers had been asked again.
type peerRecoverySummary struct {
	Reason           string
	KnownReadded     int // known/probe peers handed back to the torrent before announcing
	TrackersAsked    int
	TrackersAnswered int
	PeersFound       int // distinct peers the trackers returned
	PeersAdded       int // of those, newly added to the torrent
	DHTKicked        bool
	Skipped          string // why nothing was done, when that is the case
}

// peerRecoveryState single-flights recovery per torrent. A request that arrives while one is running
// (trackers were just added, say) marks the torrent to run once more with the new list instead of
// being lost.
var peerRecoveryState = struct {
	sync.Mutex
	running map[string]bool
	again   map[string]string
	dhtAt   map[string]time.Time
}{running: map[string]bool{}, again: map[string]string{}, dhtAt: map[string]time.Time{}}

// recoverPeersAsync starts peer recovery in the background. force bypasses the throttle (the user just
// added trackers, or playback is starting); otherwise attempts for one torrent are at most one per
// minInterval. It reports whether an attempt was started or queued.
func (e *torrentEngine) recoverPeersAsync(hash, reason string, force bool) bool {
	minInterval := 45 * time.Second
	if force {
		minInterval = 0
	}
	return e.recoverPeersThrottled(hash, reason, minInterval)
}

func (e *torrentEngine) recoverPeersThrottled(hash, reason string, minInterval time.Duration) bool {
	if hash == "" {
		return false
	}
	peerRecoveryState.Lock()
	if peerRecoveryState.running[hash] {
		peerRecoveryState.again[hash] = reason
		peerRecoveryState.Unlock()
		return true
	}
	peerTopUpAt.Lock()
	last := peerTopUpAt.m[hash]
	if minInterval > 0 && time.Since(last) < minInterval {
		peerTopUpAt.Unlock()
		peerRecoveryState.Unlock()
		return false
	}
	peerTopUpAt.m[hash] = time.Now()
	peerTopUpAt.Unlock()
	peerRecoveryState.running[hash] = true
	peerRecoveryState.Unlock()
	go func() {
		for {
			e.recoverPeers(hash, reason)
			peerRecoveryState.Lock()
			next, queued := peerRecoveryState.again[hash]
			delete(peerRecoveryState.again, hash)
			if !queued {
				delete(peerRecoveryState.running, hash)
				peerRecoveryState.Unlock()
				return
			}
			reason = next
			peerTopUpAt.Lock()
			peerTopUpAt.m[hash] = time.Now()
			peerTopUpAt.Unlock()
			peerRecoveryState.Unlock()
		}
	}()
	return true
}

// rememberPeersLocked merges peers into the torrent's known-peer memory (caller holds e.mu), so a
// swarm that drops to zero can be re-dialled from addresses that demonstrably worked, and a storage
// move/re-add carries them over. Capped so the memory cannot grow without bound.
func (e *torrentEngine) rememberPeersLocked(hash string, peers []torrent.PeerInfo) {
	if len(peers) == 0 {
		return
	}
	if e.lastPeers == nil {
		e.lastPeers = map[string][]torrent.PeerInfo{}
	}
	seen := map[string]bool{}
	var merged []torrent.PeerInfo
	for _, p := range append(append([]torrent.PeerInfo{}, peers...), e.lastPeers[hash]...) {
		if p.Addr == nil {
			continue
		}
		k := p.Addr.String()
		if seen[k] {
			continue
		}
		seen[k] = true
		merged = append(merged, p)
		if len(merged) >= maxRecoverPeers {
			break
		}
	}
	e.lastPeers[hash] = merged
}

// knownPeersSnapshot is every peer address Sail remembers for a torrent: currently connected, handed
// to it earlier, and remembered from before a pause/drop. Connected peers are remembered on the way
// past, which is what makes mid-stream recovery possible after they all leave.
func (e *torrentEngine) knownPeersSnapshot(hash string, t *torrent.Torrent) []torrent.PeerInfo {
	var connected []torrent.PeerInfo
	if t != nil {
		for _, c := range t.PeerConns() {
			if c.RemoteAddr != nil {
				connected = append(connected, torrent.PeerInfo{Addr: c.RemoteAddr})
			}
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rememberPeersLocked(hash, connected)
	seen := map[string]bool{}
	var out []torrent.PeerInfo
	for _, group := range [][]torrent.PeerInfo{connected, e.addedPeers[hash], e.lastPeers[hash]} {
		for _, p := range group {
			if p.Addr == nil || seen[p.Addr.String()] {
				continue
			}
			seen[p.Addr.String()] = true
			out = append(out, p)
			if len(out) >= maxRecoverPeers {
				return out
			}
		}
	}
	return out
}

// recoverPeers is one real peer-discovery attempt for a torrent that is missing data: hand back every
// known peer, kick a fresh DHT announce, and announce to every usable tracker ourselves asking for
// peers (the library's own announce may be backed off for minutes, and re-adding tracker addresses it
// already has announces nothing). It never holds the engine lock over the network.
func (e *torrentEngine) recoverPeers(hash, reason string) peerRecoverySummary {
	sum := peerRecoverySummary{Reason: reason}
	e.mu.Lock()
	t := e.find(hash)
	paused := e.paused[hash]
	local := e.local
	client := e.client
	e.mu.Unlock()
	if t == nil {
		sum.Skipped = "torrent not ready"
		return sum
	}
	// A magnet still waiting for its file list has no info yet; it needs discovery most of all.
	// Skipping it here left Inspect with one tracker ask and then silence while peers dropped to 0.
	if paused {
		sum.Skipped = "paused"
		return sum
	}
	if !local && t.Info() != nil && t.BytesMissing() == 0 {
		sum.Skipped = "complete"
		return sum
	}
	// 1. Known peers first: they are the fastest way back and need no tracker at all.
	known := e.knownPeersSnapshot(hash, t)
	if peers := probePeers(t, maxRecoverPeers); len(peers) > 0 {
		known = append(known, peers...)
	}
	if len(known) > 0 {
		sum.KnownReadded = t.AddPeers(known)
	}
	if local {
		// Tests: loopback only, no DHT and no tracker traffic.
		sum.Skipped = "local test engine"
		return sum
	}
	if t.Stats().ActivePeers >= 10 && reason != "trackers added" && reason != "trackers set" && reason != "force reannounce" {
		sum.Skipped = "enough peers connected"
		return sum
	}
	priv := torrentIsPrivate(t)
	// 2. DHT: a fresh announce/get_peers walk. The library's own DHT announcer is timeboxed to
	// 15 minutes per round, so a swarm lost mid-stream otherwise waits for that round to end.
	peerRecoveryState.Lock()
	dhtDue := time.Since(peerRecoveryState.dhtAt[hash]) >= time.Minute
	if dhtDue {
		peerRecoveryState.dhtAt[hash] = time.Now()
	}
	peerRecoveryState.Unlock()
	if !priv && client != nil && dhtDue {
		for _, s := range client.DhtServers() {
			if _, stop, err := t.AnnounceToDht(s); err == nil {
				sum.DHTKicked = true
				go func(stop func()) {
					time.Sleep(45 * time.Second)
					stop()
				}(stop)
			}
		}
	}
	// 3. Trackers: announce ourselves, in parallel, asking for peers, and hand what comes back to
	// the torrent. Private torrents are left to the library's own announce to their tracker.
	if !priv {
		var urls []string
		for _, u := range trackerList(t) {
			if announceableTracker(u) && len(urls) < maxTorrentTrackers {
				urls = append(urls, u)
			}
		}
		sum.TrackersAsked = len(urls)
		if len(urls) > 0 {
			left := t.Length() - t.BytesCompleted()
			if left <= 0 {
				left = 1 // size unknown yet (magnet): announce as a leecher, never a seeder
			}
			port := announcePort()
			peerID := announcePeerID()
			sem := make(chan struct{}, 8)
			var wg sync.WaitGroup
			var mu sync.Mutex
			found := map[string]torrent.PeerInfo{}
			for _, u := range urls {
				wg.Add(1)
				go func(u string) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					seeds, leechers, peers, _, err := announceOnceWithin(u, t.InfoHash(), left, port, peerID, 6*time.Second)
					// Keep the Trackers tab/probe cache honest with this answer too.
					res := &trackerProbe{at: time.Now()}
					if err != nil {
						res.msg, res.detail = friendlyTrackerErr(err), shortErr(err)
					} else {
						res.ok, res.seeds, res.leechers, res.peers = true, seeds, leechers, peers
					}
					trackerProbes.Lock()
					trackerProbes.m[hash+" "+u] = res
					trackerProbes.Unlock()
					if err != nil {
						return
					}
					mu.Lock()
					sum.TrackersAnswered++
					for _, p := range peers {
						if p.Addr != nil {
							found[p.Addr.String()] = p
						}
					}
					mu.Unlock()
				}(u)
			}
			wg.Wait()
			if len(found) > 0 {
				peers := make([]torrent.PeerInfo, 0, len(found))
				for _, p := range found {
					peers = append(peers, p)
				}
				sum.PeersFound = len(peers)
				sum.PeersAdded = t.AddPeers(peers)
				e.mu.Lock()
				e.rememberPeersLocked(hash, peers)
				e.mu.Unlock()
			}
		}
	}
	sailLogC("TORRENT", "peer recovery %s (%s): %d connected, known peers re-added %d, trackers answered %d of %d with %d peer(s) (%d new), dht kicked %v",
		hash, reason, t.Stats().ActivePeers, sum.KnownReadded, sum.TrackersAnswered, sum.TrackersAsked, sum.PeersFound, sum.PeersAdded, sum.DHTKicked)
	return sum
}
