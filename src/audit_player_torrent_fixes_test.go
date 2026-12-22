package main

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// localSeederPeer is the loopback TCP address of a test seeder. ListenAddrs()[0] is 0.0.0.0:port, and dialing
// 0.0.0.0 does not reach the seeder on every system (in the Linux sandbox it reaches something else entirely,
// so the swarm tests sat at 0 peers until their timeouts). The seeder listens on every interface, so the same
// port on 127.0.0.1 is the seeder.
func localSeederPeer(c *torrent.Client) torrent.PeerInfo {
	for _, a := range c.ListenAddrs() {
		if strings.HasPrefix(a.Network(), "tcp") {
			_, port, err := net.SplitHostPort(a.String())
			if err == nil {
				if p, err := strconv.Atoi(port); err == nil {
					return torrent.PeerInfo{Addr: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: p}, Trusted: true}
				}
			}
		}
	}
	return torrent.PeerInfo{Addr: c.ListenAddrs()[0], Trusted: true}
}

// makeTorrentBytes builds a .torrent for a folder holding the named files with the given contents.
func makeTorrentBytes(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	src := t.TempDir()
	pack := filepath.Join(src, "pack")
	if err := os.MkdirAll(pack, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(pack, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info := metainfo.Info{PieceLength: 64 << 10}
	if err := info.BuildFromFilePath(pack); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	mb, _ := bencode.Marshal(metainfo.MetaInfo{InfoBytes: ib})
	return mb
}

// P1: the production launch path must hand the player the torrent-subtitle address. It used to leave SubBase
// empty (only a unit test set it), so picking a subtitle file from inside the torrent silently did nothing.
func TestWatchLaunchCarriesTorrentSubtitleBase(t *testing.T) {
	mb := makeTorrentBytes(t, map[string][]byte{
		"movie.mkv":    make([]byte, 128<<10),
		"movie.en.srt": []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"),
	})
	e := &torrentEngine{dir: t.TempDir(), stateDir: t.TempDir(), local: true}
	t.Cleanup(e.Close)
	got, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	idx := -1
	for i, f := range got.Files {
		if filepath.Base(f.Path) == "movie.mkv" {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatalf("movie not in file list: %+v", got.Files)
	}
	a := testApp(t)
	a.torrents = e
	a.host, a.token = "127.0.0.1:1", "tok"
	oldAvail, oldStart := torrentPlayerAvailable, startTorrentPlayer
	defer func() { torrentPlayerAvailable, startTorrentPlayer = oldAvail, oldStart }()
	torrentPlayerAvailable = func() bool { return true }
	closePlayer := make(chan struct{})
	var extra playerExtra
	startTorrentPlayer = func(u, title string, x playerExtra) (<-chan struct{}, error) {
		extra = x
		return closePlayer, nil
	}
	if err := a.watchTorrent(got.Hash, idx, true, "movie"); err != nil {
		t.Fatal(err)
	}
	defer close(closePlayer)
	want := "http://127.0.0.1:1/tok/torrent-sub-file/" + got.Hash
	if extra.SubBase != want {
		t.Fatalf("SubBase = %q, want %q (torrent subtitle picks would do nothing)", extra.SubBase, want)
	}
	if len(extra.SubFiles) != 1 {
		t.Fatalf("subtitle files listed: %+v", extra.SubFiles)
	}
	args := strings.Join(mpvPlayerArgs("http://h/v", "T", "in", "sc", "sk", extra), " ")
	if !strings.Contains(args, "sail-subfile="+want) {
		t.Fatalf("player args carry no sail-subfile address: %s", args)
	}
}

// T1: inspecting a torrent that is already downloading must not hide it, reset its file priorities, or (on a
// metadata timeout) delete it. Only a torrent Inspect itself created may be removed on timeout.
func TestInspectExistingTorrentDoesNotResetOrDeleteIt(t *testing.T) {
	mb := makeTorrentBytes(t, map[string][]byte{
		"a.mkv": make([]byte, 128<<10),
		"b.mkv": make([]byte, 128<<10),
	})
	e := &torrentEngine{dir: t.TempDir(), stateDir: t.TempDir(), local: true}
	t.Cleanup(e.Close)
	got, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(got.Hash, map[int]bool{1: true}, ""); err != nil {
		t.Fatal(err)
	}
	// Re-inspect the same .torrent, as clicking the magnet/file again does.
	again, err := e.Inspect("", mb)
	if err != nil {
		t.Fatal(err)
	}
	if again.Hash != got.Hash || len(again.Files) != 2 {
		t.Fatalf("re-inspect returned %+v", again)
	}
	e.mu.Lock()
	pending := e.pending[got.Hash]
	tr := e.find(got.Hash)
	var prios []torrent.PiecePriority
	if tr != nil {
		for _, f := range tr.Files() {
			prios = append(prios, f.Priority())
		}
	}
	e.mu.Unlock()
	if pending {
		t.Fatal("re-inspect hid a downloading torrent as pending")
	}
	if tr == nil {
		t.Fatal("re-inspect removed the torrent")
	}
	if len(prios) != 2 || prios[0] != torrent.PiecePriorityNormal || prios[1] != torrent.PiecePriorityNone {
		t.Fatalf("re-inspect reset file priorities: %v", prios)
	}
	if l := e.List(); len(l) != 1 {
		t.Fatalf("torrent vanished from the list: %+v", l)
	}
}

func TestInspectTimeoutRemovesOnlyWhatItCreated(t *testing.T) {
	old := inspectWait
	inspectWait = 300 * time.Millisecond
	defer func() { inspectWait = old }()
	e := &torrentEngine{dir: t.TempDir(), stateDir: t.TempDir(), local: true}
	t.Cleanup(e.Close)
	magnet := "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"
	// Created by Inspect and no file list arrives: removed, as before.
	if _, err := e.Inspect(magnet, nil); err == nil {
		t.Fatal("a dead magnet must error")
	}
	hash, _ := inspectTargetHash(magnet, nil)
	e.mu.Lock()
	gone := e.find(hash) == nil
	e.mu.Unlock()
	if !gone {
		t.Fatal("Inspect left its own dead magnet behind")
	}
	// Already present (added by another path, still waiting for metadata): a re-inspect timeout must
	// leave it alone.
	if _, err := e.AddMagnet(magnet); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Inspect(magnet, nil); err == nil {
		t.Fatal("a dead magnet must error")
	}
	e.mu.Lock()
	still := e.find(hash) != nil
	pending := e.pending[hash]
	e.mu.Unlock()
	if !still {
		t.Fatal("re-inspect timeout deleted an existing torrent")
	}
	if pending {
		t.Fatal("re-inspect hid an existing torrent as pending")
	}
}

// T2: the dead-file skip tries every following video in episode order, and reports failure when none answer
// instead of handing back the dead file.
func TestPickSeededVideoIteratesCandidates(t *testing.T) {
	names := []string{"Show.S01E03.mkv", "Show.S01E01.mkv", "Show.S01E01.srt", "Show.S01E02.mkv", "Show.S01E04.mkv"}
	cands := seededCandidates(names, 1) // E01 chosen
	if len(cands) != 3 || cands[0] != 3 || cands[1] != 0 || cands[2] != 4 {
		t.Fatalf("candidates after E01 in episode order: %v", cands)
	}
	// E01 and E02 dead, E03 seeded: the third file is picked.
	seeded := map[int]bool{0: true}
	var tried []int
	picked, ok := pickSeededVideo(1, cands, func(i int) bool { tried = append(tried, i); return seeded[i] })
	if !ok || picked != 0 {
		t.Fatalf("picked %d ok %v, want E03 (0)", picked, ok)
	}
	if len(tried) != 3 || tried[0] != 1 || tried[1] != 3 || tried[2] != 0 {
		t.Fatalf("probe order %v", tried)
	}
	// All dead: no file is handed back as playable.
	if _, ok := pickSeededVideo(1, cands, func(int) bool { return false }); ok {
		t.Fatal("all-dead must report not ok")
	}
}

// T2 integration: with no seeder at all, every candidate times out, the stream is marked NoData, and the
// chosen file's priority is restored for a later retry.
func TestNextSeededVideoAllDeadRefusesAndRestores(t *testing.T) {
	mb := makeTorrentBytes(t, map[string][]byte{
		"Show.S01E01.mkv": make([]byte, 128<<10),
		"Show.S01E02.mkv": make([]byte, 128<<10),
		"Show.S01E03.mkv": make([]byte, 128<<10),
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
	picked, ok := e.nextSeededVideo(got.Hash, idx, 200*time.Millisecond)
	if ok {
		t.Fatalf("no seeder, yet file %d reported playable", picked)
	}
	e.mu.Lock()
	st := e.streams[got.Hash]
	tr := e.find(got.Hash)
	prio := tr.Files()[idx].Priority()
	e.mu.Unlock()
	if !st.NoData || st.File != idx {
		t.Fatalf("stream state after all-dead: %+v", st)
	}
	if prio != torrent.PiecePriorityNormal {
		t.Fatalf("chosen file priority %v, want normal for a later retry", prio)
	}
	// A later request keeps the all-dead answer instead of serving the dead file.
	if _, ok := e.probeStreamOnce(got.Hash, idx, time.Second); ok {
		// Probed was not set by the direct call above; set it as the handler path does and re-check.
		e.mu.Lock()
		e.streams[got.Hash].Probed = true
		e.mu.Unlock()
		if _, ok := e.probeStreamOnce(got.Hash, idx, time.Second); ok {
			t.Fatal("probeStreamOnce served a file already proved dead")
		}
	}
}

// P12: an empty panel write must carry empty arrays/maps, never JSON null, so a hop clears the old rows.
func TestSubPanelWriteNeverNull(t *testing.T) {
	dir := t.TempDir()
	if err := writeMpvSubsFileNote(dir, nil, nil, nil, ""); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "sail-subs.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"user_langs":[]`, `"torrent_files":[]`, `"online":{}`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("panel file %s missing %s", b, want)
		}
	}
	if strings.Contains(string(b), "null") {
		t.Fatalf("panel file carries null: %s", b)
	}
	// The skin clears rows on a missing/null field instead of keeping the previous episode's.
	if !strings.Contains(mpvSkinLua, `state.online = type(t.online) == "table" and t.online or {}`) ||
		!strings.Contains(mpvSkinLua, `state.torrent_files = type(t.torrent_files) == "table" and t.torrent_files or {}`) {
		t.Fatal("skin read_subfeed does not clear stale subtitle rows")
	}
}

// P3: dragging seek/volume/speed follows the mouse (the mouse-pos observer applies the drag, seeks are
// throttled, and the release lands the final position).
func TestSkinDragFollowsMouse(t *testing.T) {
	obs := strings.Index(mpvSkinLua, `mp.observe_property("mouse-pos"`)
	drag := strings.Index(mpvSkinLua, "apply_drag(true)")
	hit := strings.Index(mpvSkinLua, "local function hit_at_impl")
	if obs < 0 || drag < obs || (hit >= 0 && drag > hit) {
		t.Fatal("mouse-pos observer does not apply an active drag")
	}
	if !strings.Contains(mpvSkinLua, "state.seek_drag or state.vol_drag or state.speed_drag") {
		t.Fatal("drag check does not cover seek/volume/speed")
	}
	if !strings.Contains(mpvSkinLua, "state.last_drag_seek") {
		t.Fatal("drag seeks are not throttled")
	}
	up := strings.Index(mpvSkinLua, `e.event == "up"`)
	if up < 0 || !strings.Contains(mpvSkinLua[up:up+400], "apply_drag()") {
		t.Fatal("mouse release does not apply the final drag position")
	}
}

// P11: a subtitle pick loads the new subtitle before dropping the old external one, and a newer pick
// supersedes one still loading.
func TestSubPickKeepsOldSubtitleUntilNewLoads(t *testing.T) {
	if !strings.Contains(mpvLuaScript, "drop_external_subs(mp.get_property_number(\"sid\"))") {
		t.Fatal("old external subtitle is not dropped only after the new one is selected")
	}
	if strings.Contains(mpvLuaScript, "drop_external_subs()\n  mp.command_native_async") {
		t.Fatal("a pick still drops the current subtitle before the async load")
	}
	if !strings.Contains(mpvLuaScript, "subgen") || !strings.Contains(mpvLuaScript, "gen ~= subgen") {
		t.Fatal("subtitle picks are not serialised by generation")
	}
	if !strings.Contains(mpvLuaScript, "add_sub_url(opts.subfile") {
		t.Fatal("torrent subtitle pick does not use the guarded loader")
	}
}

// M8: the tool-update check defines mp in its own scope (it used to reference the mp from toolsRefresh,
// throwing a ReferenceError the catch swallowed, so the update banner never appeared).
func TestToolsLaunchCheckDefinesMp(t *testing.T) {
	js := string(toolsUIJS)
	start := strings.Index(js, "async function toolsLaunchCheck")
	if start < 0 {
		t.Fatal("toolsLaunchCheck not found")
	}
	body := js[start:]
	def := strings.Index(body, "const mp=(s.tools||[]).find(t=>t.ID==='mpv')")
	use := strings.Index(body, "if(mp&&")
	if def < 0 || use < 0 || def > use {
		t.Fatal("toolsLaunchCheck uses mp without defining it first")
	}
}

// S2: a subtitle search that finishes after a hop publishes nothing; the current episode's session stands.
func TestSubSearchGenerationDropsStaleResults(t *testing.T) {
	hash := "s2-generation-test"
	genOld := beginSubSearch(hash, "Show.S01E01.mkv", "en")
	genNew := beginSubSearch(hash, "Show.S01E02.mkv", "en") // the hop
	if publishSubCands(hash, "Show.S01E01.mkv", "en", genOld, []subCand{{Name: "old.srt"}}) {
		t.Fatal("stale search published its candidates over the new episode")
	}
	ss := getSubSession(hash)
	if ss == nil || ss.File != "Show.S01E02.mkv" || len(ss.Cands) != 0 {
		t.Fatalf("session after stale publish: %+v", ss)
	}
	if subSearchCurrent(hash, "Show.S01E01.mkv", genOld) {
		t.Fatal("old generation still current")
	}
	if !publishSubCands(hash, "Show.S01E02.mkv", "en", genNew, []subCand{{Name: "new.srt"}}) {
		t.Fatal("current search could not publish")
	}
	if ss := getSubSession(hash); len(ss.Cands) != 1 || ss.Cands[0].Name != "new.srt" {
		t.Fatalf("session after current publish: %+v", ss)
	}
}
