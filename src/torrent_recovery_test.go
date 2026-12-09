package main

import (
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"github.com/anacrolix/torrent/tracker"
)

// A failed check of a tracker is retried a minute later while the torrent has no peer at all, so the tab
// cannot sit on a failure from before the connection came back.
func TestProbeEveryRetriesFastWhileNoPeers(t *testing.T) {
	failed := &trackerProbe{ok: false}
	if d := probeEvery(failed, true); d != time.Minute {
		t.Fatalf("no peers: %v", d)
	}
	if d := probeEvery(failed, false); d != 10*time.Minute {
		t.Fatalf("with peers: %v", d)
	}
	if d := probeEvery(&trackerProbe{ok: true}, false); d != time.Minute {
		t.Fatalf("working: %v", d)
	}
	if d := probeEvery(nil, false); d != time.Minute {
		t.Fatalf("first check: %v", d)
	}
}

// Opening the Trackers tab must not show a check from ten minutes ago as the current state.
func TestResetTrackerProbesForgetsFailures(t *testing.T) {
	trackerProbes.Lock()
	trackerProbes.m = map[string]*trackerProbe{
		"aa udp://one.example/announce": {ok: false, msg: "No response"},
		"aa udp://two.example/announce": {ok: false, msg: "No response"},
		"bb udp://one.example/announce": {ok: true},
	}
	trackerProbes.Unlock()
	e := &torrentEngine{}
	e.ResetTrackerProbes("aa")
	trackerProbes.Lock()
	n := len(trackerProbes.m)
	_, kept := trackerProbes.m["bb udp://one.example/announce"]
	trackerProbes.Unlock()
	if n != 1 || !kept {
		t.Fatalf("after reset: %d entries, other torrent kept %v", n, kept)
	}
	e.ResetTrackerProbes("")
	trackerProbes.Lock()
	n = len(trackerProbes.m)
	trackerProbes.Unlock()
	if n != 0 {
		t.Fatalf("reset all left %d", n)
	}
}

// A machine that cannot look a name up and a tracker whose name does not exist are different sentences.
func TestFriendlyTrackerErrSeparatesNetworkFromNames(t *testing.T) {
	cases := []struct{ in, want string }{
		{"lookup tracker.example on 10.0.0.1:53: no such host", "Address not found"},
		{"lookup tracker.example on 10.0.0.1:53: server misbehaving", "No internet connection"},
		{"lookup tracker.example on 10.0.0.1:53: dial udp 10.0.0.1:53: connect: network is unreachable", "No internet connection"},
		{"dial tcp 1.2.3.4:80: i/o timeout", "No response"},
		{"dial tcp 1.2.3.4:80: connect: connection refused", "Connection refused"},
		{"tracker returned error: torrent not registered", "Tracker refused the request"},
	}
	for _, c := range cases {
		if got := friendlyTrackerErr(errors.New(c.in)); got != c.want {
			t.Errorf("%q -> %q, want %q", c.in, got, c.want)
		}
	}
}

// A tracker answer becomes dialable addresses, and nothing else.
func TestAnnouncePeersKeepsOnlyDialable(t *testing.T) {
	got := announcePeers([]tracker.Peer{
		{IP: net.ParseIP("1.2.3.4"), Port: 6881},
		{IP: net.ParseIP("1.2.3.4"), Port: 0},
		{IP: nil, Port: 6881},
		{IP: net.IPv4zero, Port: 6881},
		{IP: net.ParseIP("2001:db8::1"), Port: 51413},
	})
	if len(got) != 2 {
		t.Fatalf("kept %d addresses: %v", len(got), got)
	}
}

// A tracker that came from the fetched public list is covered by the top-up too: its peers reach the
// torrent even though it is not in the .torrent's own announce list.
func TestPublicListTrackerPeersReachTheTorrent(t *testing.T) {
	src := t.TempDir()
	data := make([]byte, 128<<10)
	rand.Read(data)
	if err := os.WriteFile(filepath.Join(src, "b.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(src); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	mi := metainfo.MetaInfo{InfoBytes: ib, AnnounceList: [][]string{{"udp://127.0.0.1:1/announce"}}}

	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = filepath.Dir(src)
	cfg.Seed = true
	cfg.ListenPort = 0 // ephemeral: several seeders run in one test binary
	cfg.NoDHT = true
	cfg.DisableTrackers = true
	cfg.DisableIPv6 = true
	cfg.DefaultStorage = storage.NewFile(filepath.Dir(src))
	seeder, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	st, err := seeder.AddTorrent(&mi)
	if err != nil {
		t.Fatal(err)
	}
	<-st.GotInfo()
	st.VerifyData()
	pieces := len(info.Pieces) / 20
	for i := 0; i < 100 && st.Stats().PiecesComplete != pieces; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if got := st.Stats().PiecesComplete; got != pieces {
		t.Fatalf("seeder verified %d of %d pieces", got, pieces)
	}
	_, port, err := net.SplitHostPort(seeder.ListenAddrs()[0].String())
	if err != nil {
		t.Fatal(err)
	}
	loop, err := net.ResolveTCPAddr("tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		t.Fatal(err)
	}

	dst := t.TempDir()
	e := &torrentEngine{dir: dst, set: TorrentSettings{NoDHT: true, NoPortForward: true}.clean()}
	defer e.Close()
	mb, _ := bencode.Marshal(mi)
	got, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	lt := e.find(got.Hash)
	e.mu.Unlock()
	if err := e.Start(got.Hash, nil, ""); err != nil {
		t.Fatal(err)
	}

	// A tracker that only ever arrives from the public list, never from the .torrent.
	public := "udp://public-list.example:6969/announce"
	lt.AddTrackers([][]string{{public}})
	if !strings.Contains(strings.Join(trackerList(lt), " "), public) {
		t.Fatalf("the public tracker is not in the torrent's list: %v", trackerList(lt))
	}
	seedProbe(got.Hash, public, loop)
	forgetTopUp(got.Hash)
	e.topUpPeers()

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) && lt.BytesCompleted() == 0 {
		time.Sleep(100 * time.Millisecond)
	}
	if got := lt.BytesCompleted(); got == 0 {
		t.Fatalf("no data arrived from the public-list tracker's peer (peers %d)", lt.Stats().ActivePeers)
	} else {
		t.Logf("bytes completed from the public-list tracker's peer: %d", got)
	}
}

// A swarm of peers that accept the connection and never answer the handshake must not be able to hold every
// dial slot: the count of unanswered dials stays at the cap and a live peer still delivers data.
func TestDeadHalfOpenPeersDoNotStarveALiveOne(t *testing.T) {
	// Peers that accept TCP and then say nothing. They are what an unreachable swarm looks like to the client.
	var silent []net.Listener
	for i := 0; i < 40; i++ {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		silent = append(silent, l)
		go func(l net.Listener) {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				_ = c // held open, never written to
			}
		}(l)
		defer l.Close()
	}

	src := t.TempDir()
	data := make([]byte, 128<<10)
	rand.Read(data)
	if err := os.WriteFile(filepath.Join(src, "c.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(src); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	mi := metainfo.MetaInfo{InfoBytes: ib, AnnounceList: [][]string{{"udp://127.0.0.1:1/announce"}}}

	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = filepath.Dir(src)
	cfg.Seed = true
	cfg.ListenPort = 0 // ephemeral: several seeders run in one test binary
	cfg.NoDHT = true
	cfg.DisableTrackers = true
	cfg.DisableIPv6 = true
	cfg.DefaultStorage = storage.NewFile(filepath.Dir(src))
	seeder, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	st, err := seeder.AddTorrent(&mi)
	if err != nil {
		t.Fatal(err)
	}
	<-st.GotInfo()
	st.VerifyData()
	pieces := len(info.Pieces) / 20
	for i := 0; i < 100 && st.Stats().PiecesComplete != pieces; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	_, port, err := net.SplitHostPort(seeder.ListenAddrs()[0].String())
	if err != nil {
		t.Fatal(err)
	}
	loop, err := net.ResolveTCPAddr("tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		t.Fatal(err)
	}

	dst := t.TempDir()
	e := &torrentEngine{dir: dst, set: TorrentSettings{NoDHT: true, NoPortForward: true}.clean()}
	defer e.Close()
	mb, _ := bencode.Marshal(mi)
	got, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	lt := e.find(got.Hash)
	e.mu.Unlock()
	if err := e.Start(got.Hash, nil, ""); err != nil {
		t.Fatal(err)
	}

	var dead []torrent.PeerInfo
	for _, l := range silent {
		addr, err := net.ResolveTCPAddr("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		dead = append(dead, torrent.PeerInfo{Addr: addr})
	}
	// The silent peers go in first, so they are queued ahead of the live one.
	lt.AddPeers(dead)
	seedProbe(got.Hash, "udp://127.0.0.1:1/announce", loop)
	forgetTopUp(got.Hash)
	e.topUpPeers()

	deadline := time.Now().Add(25 * time.Second)
	maxHalfOpen := 0
	for time.Now().Before(deadline) && lt.BytesCompleted() == 0 {
		if n := lt.Stats().HalfOpenPeers; n > maxHalfOpen {
			maxHalfOpen = n
		}
		time.Sleep(50 * time.Millisecond)
	}
	if maxHalfOpen > maxHalfOpenPerTorrent {
		t.Fatalf("%d unanswered dials at once, cap is %d", maxHalfOpen, maxHalfOpenPerTorrent)
	}
	if lt.BytesCompleted() == 0 {
		t.Fatalf("no data arrived while %d dials were unanswered", maxHalfOpen)
	}
	t.Logf("live peer delivered %d bytes while at most %d dials were unanswered", lt.BytesCompleted(), maxHalfOpen)
}

// An address that only resolves inside I2P or Tor is not a tracker this client can reach.
func TestUnreachableTrackersAreDropped(t *testing.T) {
	for _, u := range []string{
		"udp://opentracker.i2p.rocks:6969/announce",
		"http://tracker.example.i2p/announce",
		"http://abcdefg.onion/announce",
	} {
		if validTrackerURL(u) {
			t.Errorf("%q was accepted", u)
		}
	}
	for _, u := range []string{
		"udp://tracker.opentrackr.org:1337/announce",
		"https://tracker.torrent.eu.org:451/announce",
	} {
		if !validTrackerURL(u) {
			t.Errorf("%q was rejected", u)
		}
	}
}

// seedProbe records what a tracker answered, far enough in the future that the next background check does
// not overwrite it while the test runs.
func seedProbe(hash, url string, addrs ...net.Addr) {
	peers := make([]torrent.PeerInfo, 0, len(addrs))
	for _, a := range addrs {
		peers = append(peers, torrent.PeerInfo{Addr: a})
	}
	trackerProbes.Lock()
	trackerProbes.m[hash+" "+url] = &trackerProbe{at: time.Now().Add(time.Hour), ok: true, peers: peers}
	trackerProbes.Unlock()
}

// forgetTopUp drops the once-a-minute guard so the test can call topUpPeers again at once.
func forgetTopUp(hash string) {
	peerTopUpAt.Lock()
	delete(peerTopUpAt.m, hash)
	peerTopUpAt.Unlock()
}

func waitStatus(t *testing.T, e *torrentEngine, hash, want string, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		for _, ti := range e.List() {
			if ti.Hash == hash && ti.Status == want {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("status %q never reached: %+v", want, e.List())
}

func waitPeers(t *testing.T, lt *torrent.Torrent, n int, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	max := 0
	for time.Now().Before(deadline) {
		if got := lt.Stats().ActivePeers; got >= n {
			return
		} else if got > max {
			max = got
		}
		time.Sleep(100 * time.Millisecond)
	}
	st := lt.Stats()
	t.Fatalf("%d peer(s) never connected (most seen at once: %d, half-open %d, pending %d, bytes read %d)",
		n, max, st.HalfOpenPeers, st.PendingPeers, st.BytesRead.Int64())
}

// A torrent that has no peer at all is handed the peers its trackers already reported, and that alone
// brings it back: no manual reannounce, no working tracker, no DHT. This is the path that replaces the
// top-up which called AddTrackers with addresses the library already had and announced nothing.
func TestStalledTorrentRecoversFromProbePeers(t *testing.T) {
	src := t.TempDir()
	data := make([]byte, 256<<10)
	rand.Read(data)
	if err := os.WriteFile(filepath.Join(src, "a.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(src); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	// The tracker address is dead on purpose: the client's own announce cannot supply a peer here, so any
	// peer that connects came from the hand-over under test.
	mi := metainfo.MetaInfo{InfoBytes: ib, AnnounceList: [][]string{{"udp://127.0.0.1:1/announce"}}}
	mb, _ := bencode.Marshal(mi)

	cfg := torrent.NewDefaultClientConfig()
	// BuildFromFilePath names the torrent after the directory it was given, so the client's data dir
	// has to be that directory's parent for the seeder to find a.bin and verify it.
	cfg.DataDir = filepath.Dir(src)
	cfg.Seed = true
	cfg.ListenPort = 0 // ephemeral: several seeders run in one test binary
	cfg.NoDHT = true
	cfg.DisableTrackers = true
	cfg.DisableIPv6 = true
	cfg.DefaultStorage = storage.NewFile(filepath.Dir(src))
	seeder, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	st, err := seeder.AddTorrent(&mi)
	if err != nil {
		t.Fatal(err)
	}
	<-st.GotInfo()
	st.VerifyData()
	// info.Pieces is the concatenated 20-byte hashes, so the piece count is a twentieth of its length.
	pieces := len(info.Pieces) / 20
	for i := 0; i < 100 && st.Stats().PiecesComplete != pieces; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if got := st.Stats().PiecesComplete; got != pieces {
		t.Fatalf("seeder verified %d of %d pieces", got, pieces)
	}

	dst := t.TempDir()
	e := &torrentEngine{dir: dst, set: TorrentSettings{NoDHT: true, NoPortForward: true}.clean()}
	defer e.Close()
	got, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	lt := e.find(got.Hash)
	e.mu.Unlock()
	if err := e.Start(got.Hash, nil, ""); err != nil {
		t.Fatal(err)
	}

	// Nothing finds this torrent a peer on its own.
	waitStatus(t, e, got.Hash, "stalled", 20*time.Second)
	time.Sleep(3 * time.Second)
	if n := lt.Stats().ActivePeers; n != 0 {
		t.Fatalf("a peer connected without the hand-over: %d", n)
	}

	url := "udp://127.0.0.1:1/announce"
	// The seeder listens on 0.0.0.0, which is not a dialable address; a real tracker answer names a
	// routable one, so the hand-over gets loopback with the seeder's port.
	_, port, err := net.SplitHostPort(seeder.ListenAddrs()[0].String())
	if err != nil {
		t.Fatal(err)
	}
	loop, err := net.ResolveTCPAddr("tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		t.Fatal(err)
	}
	seedProbe(got.Hash, url, loop)
	forgetTopUp(got.Hash)
	e.topUpPeers()

	// Nothing else can supply a peer here: the only tracker is dead, DHT is off and the torrent had no
	// connection a moment ago. Data arriving is the hand-over working.
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) && lt.BytesCompleted() == 0 {
		time.Sleep(100 * time.Millisecond)
	}
	if got := lt.BytesCompleted(); got == 0 {
		t.Fatalf("no data arrived after the hand-over (peers %d)", lt.Stats().ActivePeers)
	} else {
		t.Logf("bytes completed from the handed-over peer: %d", got)
	}
}
