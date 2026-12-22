package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
)

// Build 5.1 regression tests: tracker paste parsing, staying on the chosen episode, peer recovery
// asking for peers, and the stream-only Keep/Delete question.

func TestBuild51ParsePastedTrackerList(t *testing.T) {
	// A realistic paste: blank lines between entries (ngosang style), commas, semicolons, quotes,
	// brackets, a ws/wss pair, a duplicate, a Tor/I2P address, junk, and one missing /announce.
	paste := "\n" +
		"udp://tracker.opentrackr.org:1337/announce\n\n" +
		"udp://open.stealth.si:80/announce,\n" +
		"'https://tracker.example.com:443/announce';\n" +
		"[udp://tracker.example.org:451/announce]\n" +
		"\"wss://tracker.openwebtorrent.com\"\n" +
		"ws://tracker.btorrent.xyz:80/announce udp://tracker.opentrackr.org:1337/announce\n" +
		"udp://opentracker.i2p.rocks:6969/announce\n" +
		"not-a-tracker\n" +
		"UDP://TRACKER.EXAMPLE.NET:6969\n" +
		"ftp://tracker.example.org/announce\n"
	res := parseTrackerInput([]string{paste}, nil)
	want := []string{
		"udp://tracker.opentrackr.org:1337/announce",
		"udp://open.stealth.si:80/announce",
		"https://tracker.example.com:443/announce",
		"udp://tracker.example.org:451/announce",
		"wss://tracker.openwebtorrent.com/announce",
		"ws://tracker.btorrent.xyz:80/announce",
		"udp://tracker.example.net:6969/announce",
	}
	if len(res.Accepted) != len(want) {
		t.Fatalf("accepted %v, want %v (rejected %v)", res.Accepted, want, res.Rejected)
	}
	for i, u := range want {
		if res.Accepted[i] != u {
			t.Fatalf("accepted[%d] = %q, want %q", i, res.Accepted[i], u)
		}
	}
	reasons := map[string]string{}
	for _, r := range res.Rejected {
		reasons[r.Input] = r.Reason
	}
	for input, substr := range map[string]string{
		"udp://tracker.opentrackr.org:1337/announce": "duplicate",
		"udp://opentracker.i2p.rocks:6969/announce":  "Tor/I2P",
		"not-a-tracker":                      "missing",
		"ftp://tracker.example.org/announce": "not a tracker scheme",
	} {
		if !strings.Contains(reasons[input], substr) {
			t.Fatalf("rejection for %q = %q, want containing %q (all %v)", input, reasons[input], substr, res.Rejected)
		}
	}
}

func TestBuild51SetAndAddTrackersApplyUsableEntries(t *testing.T) {
	e := &torrentEngine{dir: t.TempDir(), local: true}
	h, err := e.AddMagnet("magnet:?xt=urn:btih:1111111111111111111111111111111111111111&tr=udp%3A%2F%2Fopentracker.i2p.rocks%3A6969%2Fannounce")
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	// The editor sends the whole list back on Save, including the torrent's own unusable entry.
	// That used to fail the entire save with "no valid tracker address".
	res, err := e.SetTrackersReport(h, []string{
		"udp://opentracker.i2p.rocks:6969/announce",
		"wss://tracker.openwebtorrent.com",
		"udp://tracker.opentrackr.org:1337/announce\n\nudp://open.stealth.si:80/announce,",
	})
	if err != nil {
		t.Fatalf("mixed list refused: %v (%+v)", err, res)
	}
	if len(res.Accepted) != 3 || len(res.Rejected) != 1 {
		t.Fatalf("set report %+v", res)
	}
	if got := trackerList(e.find(h)); len(got) != 3 {
		t.Fatalf("trackers after set: %v", got)
	}
	// Add: one blob, one duplicate of an existing entry, one new, one junk.
	res, err = e.AddTrackersReport(h, []string{"udp://tracker.opentrackr.org:1337/announce; https://tracker.example.com/announce, junk"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Accepted) != 1 || res.Accepted[0] != "https://tracker.example.com/announce" || len(res.Rejected) != 2 {
		t.Fatalf("add report %+v", res)
	}
	if got := trackerList(e.find(h)); len(got) != 4 {
		t.Fatalf("trackers after add: %v", got)
	}
	// Nothing usable: error, and the old list survives.
	if _, err := e.SetTrackersReport(h, []string{"nonsense", "ftp://x.example/a"}); err == nil {
		t.Fatal("all-invalid set accepted")
	}
	if got := trackerList(e.find(h)); len(got) != 4 {
		t.Fatalf("all-invalid set changed the list: %v", got)
	}
}

func TestBuild51TrackerAPIReportsAcceptedAndRejected(t *testing.T) {
	e := &torrentEngine{dir: t.TempDir(), local: true}
	h, err := e.AddMagnet("magnet:?xt=urn:btih:2222222222222222222222222222222222222222")
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	a := testApp(t)
	a.torrents = e
	body := `{"Action":"add-trackers","Hash":"` + h + `","TrackerText":"udp://tracker.opentrackr.org:1337/announce\n\n'wss://tracker.openwebtorrent.com',\nudp://opentracker.i2p.rocks:6969/announce"}`
	w := httptest.NewRecorder()
	a.torrentRoute(w, httptest.NewRequest("POST", "/api/torrents", strings.NewReader(body)))
	if w.Code != 200 {
		t.Fatalf("add-trackers status %d body %s", w.Code, w.Body.String())
	}
	var out struct {
		OK       bool               `json:"ok"`
		Accepted []string           `json:"accepted"`
		Rejected []trackerRejection `json:"rejected"`
		Added    int                `json:"added"`
		Skipped  int                `json:"skipped"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Added != 2 || out.Skipped != 1 || len(out.Rejected) != 1 || out.Rejected[0].Reason == "" {
		t.Fatalf("api report %+v body %s", out, w.Body.String())
	}
}

func TestBuild51AnnounceAsksForPeers(t *testing.T) {
	// NumWant=0 told trackers to return no peers, which starved every recovery path.
	a := announceRequestFor("udp://tracker.example.com:6969/announce", [20]byte{1}, 123, 6881, announcePeerID(), context.Background())
	if a.Request.NumWant <= 0 {
		t.Fatalf("announce NumWant = %d, want > 0", a.Request.NumWant)
	}
}

func TestBuild51StreamStaysOnChosenEpisodeWhileDiscoveryAlive(t *testing.T) {
	mb := makeTorrentBytes(t, map[string][]byte{
		"Show.S01E01.mkv": make([]byte, 128<<10),
		"Show.S01E02.mkv": make([]byte, 128<<10),
	})
	e := &torrentEngine{dir: t.TempDir(), stateDir: t.TempDir(), local: true}
	t.Cleanup(e.Close)
	got, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	idx := -1
	for i, f := range got.Files {
		if strings.Contains(f.Path, "E01") {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatalf("E01 not found: %+v", got.Files)
	}
	// A tracker answered reporting seeders, but no peer is connected yet: the cold-swarm case
	// that used to silently move playback to E02 after 6 s.
	tr := "udp://tracker.example.com:6969/announce"
	e.mu.Lock()
	e.find(got.Hash).AddTrackers([][]string{{tr}})
	if e.streams == nil {
		e.streams = map[string]*torrentStreamState{}
	}
	e.streams[got.Hash] = &torrentStreamState{File: idx, Temp: true}
	e.mu.Unlock()
	trackerProbes.Lock()
	trackerProbes.m[got.Hash+" "+tr] = &trackerProbe{at: time.Now(), ok: true, seeds: 295, leechers: 46}
	trackerProbes.Unlock()
	defer func() {
		trackerProbes.Lock()
		delete(trackerProbes.m, got.Hash+" "+tr)
		trackerProbes.Unlock()
	}()

	picked, ok := e.nextSeededVideo(got.Hash, idx, 200*time.Millisecond)
	if picked != idx {
		t.Fatalf("picked file %d, want chosen %d (no silent episode switch)", picked, idx)
	}
	if !ok {
		t.Fatal("discovery alive (tracker reports seeders) must not be refused as unseeded")
	}
	e.mu.Lock()
	st := e.streams[got.Hash]
	e.mu.Unlock()
	if st.File != idx || st.NoData || !strings.Contains(st.Note, "Waiting for a peer") {
		t.Fatalf("stream state %+v", st)
	}
}

func TestBuild51StreamRefusesOnlyWhenDiscoveryDeadAndReprobesLater(t *testing.T) {
	mb := makeTorrentBytes(t, map[string][]byte{
		"Show.S01E01.mkv": make([]byte, 128<<10),
		"Show.S01E02.mkv": make([]byte, 128<<10),
	})
	e := &torrentEngine{dir: t.TempDir(), stateDir: t.TempDir(), local: true}
	t.Cleanup(e.Close)
	got, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	idx := 0
	for i, f := range got.Files {
		if strings.Contains(f.Path, "E01") {
			idx = i
		}
	}
	e.mu.Lock()
	if e.streams == nil {
		e.streams = map[string]*torrentStreamState{}
	}
	e.streams[got.Hash] = &torrentStreamState{File: idx, Temp: true}
	e.mu.Unlock()
	if picked, ok := e.probeStreamOnce(got.Hash, idx, 150*time.Millisecond); ok || picked != idx {
		t.Fatalf("dead discovery: picked %d ok %v, want chosen file refused", picked, ok)
	}
	// A fresh no-data answer stands briefly...
	if _, ok := e.probeStreamOnce(got.Hash, idx, time.Second); ok {
		t.Fatal("fresh no-data answer must stand")
	}
	// ...but expires, so a later retry probes again instead of replaying the 503 forever.
	e.mu.Lock()
	e.streams[got.Hash].ProbedAt = time.Now().Add(-streamReprobeAfter - time.Second)
	e.mu.Unlock()
	began := time.Now()
	if _, ok := e.probeStreamOnce(got.Hash, idx, 150*time.Millisecond); ok {
		t.Fatal("still no discovery, still refused")
	}
	if time.Since(began) < 100*time.Millisecond {
		t.Fatal("expired no-data answer was not re-probed")
	}
}

func TestBuild51StreamOnlyPromptAfterServedBytes(t *testing.T) {
	// Playback report missed, but bytes were served: closing must still raise Keep/Delete.
	e := &torrentEngine{streams: map[string]*torrentStreamState{
		"h1": {File: 0, Temp: true, Served: 8 << 20},
		"h2": {File: 0, Temp: true},
	}}
	e.StreamReleased("h1", false)
	if !e.streams["h1"].Closed {
		t.Fatal("served bytes but no Keep/Delete question")
	}
	if temp, closed := e.streamClosedPending("h1"); !temp || !closed {
		t.Fatalf("streamClosedPending = %v %v", temp, closed)
	}
	e.StreamReleased("h2", false)
	if e.streams["h2"].Closed {
		t.Fatal("nothing played/served/downloaded must stay retryable, not prompt")
	}
	// noteStreamServed accumulates and clears the waiting note.
	e.streams["h2"].Note = "Waiting for a peer"
	e.noteStreamServed("h2", 1024)
	if e.streams["h2"].Served != 1024 || e.streams["h2"].Note != "" {
		t.Fatalf("noteStreamServed: %+v", e.streams["h2"])
	}
	e.StreamReleased("h2", false)
	if !e.streams["h2"].Closed {
		t.Fatal("after served bytes the question must be raised")
	}
}

func TestBuild51KnownPeersSnapshotDedupes(t *testing.T) {
	addr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 6881}
	other := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 6882}
	e := &torrentEngine{
		lastPeers:  map[string][]torrent.PeerInfo{"h": {{Addr: addr}, {Addr: other}}},
		addedPeers: map[string][]torrent.PeerInfo{"h": {{Addr: addr}}},
	}
	got := e.knownPeersSnapshot("h", nil)
	if len(got) != 2 {
		t.Fatalf("known peers %v, want 2 distinct", got)
	}
}

func TestBuild51RecoveryHandsBackKnownPeers(t *testing.T) {
	e, hash, idx, data, _, peer := streamSwarmPeer(t)
	if err := e.StreamStart(hash, idx, true); err != nil {
		t.Fatal(err)
	}
	// Only the probe cache knows the seeder now.
	e.mu.Lock()
	delete(e.addedPeers, hash)
	delete(e.lastPeers, hash)
	tr := "udp://tracker.example.com:6969/announce"
	e.find(hash).AddTrackers([][]string{{tr}})
	e.mu.Unlock()
	seedProbe(hash, tr, peer.Addr.(*net.TCPAddr))
	defer func() {
		trackerProbes.Lock()
		delete(trackerProbes.m, hash+" "+tr)
		trackerProbes.Unlock()
	}()
	sum := e.recoverPeers(hash, "test")
	if sum.Skipped != "local test engine" {
		t.Fatalf("local recovery summary %+v", sum)
	}
	rd, _, err := e.streamReader(hash, idx)
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	done := make(chan int, 1)
	go func() {
		buf := make([]byte, len(data))
		n := 0
		for n < len(buf) {
			m, err := rd.Read(buf[n:])
			n += m
			if err != nil {
				break
			}
		}
		done <- n
	}()
	select {
	case n := <-done:
		if n != len(data) {
			t.Fatalf("streamed %d of %d bytes after recovery", n, len(data))
		}
	case <-time.After(40 * time.Second):
		t.Fatal("stream timed out after recovery")
	}
}

// A magnet waiting for its file list has no info; recovery must still run for it
// (live: peers dropped to 0 total and Inspect sat silent for the full 90s).
func TestMagnetInspectRecoveryWithoutInfo(t *testing.T) {
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	h, err := e.AddMagnet("magnet:?xt=urn:btih:3333333333333333333333333333333333333333")
	if err != nil {
		t.Fatal(err)
	}
	if e.find(h).Info() != nil {
		t.Skip("info arrived unexpectedly in local test")
	}
	sum := e.recoverPeers(h, "magnet inspect")
	if sum.Skipped == "torrent not ready" {
		t.Fatalf("recovery skipped a magnet without info: %+v", sum)
	}
}
