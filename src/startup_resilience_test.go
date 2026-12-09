package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// heavyTorrentBytes builds a torrent shaped like the one that stopped Sail from opening on 9 Dec: 86 announce tiers
// holding 171 addresses, twelve of them without any /announce path, ten files of 2.24 GB in total, 4 MiB pieces and a
// web seed list. Only the names are changed; the structure is the same, so this is the regression case for that crash.
func heavyTorrentBytes(t *testing.T) []byte {
	t.Helper()
	sizes := []int64{1743513207, 319348167, 108933329, 49473116, 16711415, 277, 103424, 155, 4539599, 69}
	info := metainfo.Info{PieceLength: 4 << 20, Name: "fixture-pack"}
	var total int64
	for i, size := range sizes {
		info.Files = append(info.Files, metainfo.FileInfo{Path: []string{"part-" + string(rune('a'+i)) + ".bin"}, Length: size})
		total += size
	}
	pieces := (total + info.PieceLength - 1) / info.PieceLength
	info.Pieces = make([]byte, pieces*20)
	ib, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var tiers metainfo.AnnounceList
	host := 0
	for tier := 0; tier < 86; tier++ {
		host++
		var urls []string
		switch tier % 4 {
		case 0:
			urls = append(urls, "udp://tracker"+strconv.Itoa(host)+".example:6969/announce")
		case 1:
			urls = append(urls, "http://tracker"+strconv.Itoa(host)+".example:80/announce")
		case 2:
			urls = append(urls, "https://tracker"+strconv.Itoa(host)+".example:443/announce")
		case 3:
			urls = append(urls, "udp://tracker"+strconv.Itoa(host)+".example:1337/announce")
		}
		// Every other tier carries a second address, and twelve addresses in total have no path at all.
		if tier%2 == 0 {
			host++
			if tier%14 == 0 && tier/14 < 12 {
				urls = append(urls, "udp://bare"+strconv.Itoa(host)+".example:2710")
			} else {
				urls = append(urls, "udp://tracker"+strconv.Itoa(host)+".example:6969/announce")
			}
		}
		tiers = append(tiers, urls)
	}
	mb, err := bencode.Marshal(metainfo.MetaInfo{InfoBytes: ib, AnnounceList: tiers, UrlList: []string{"https://seed1.invalid/files/", "https://seed2.invalid/files/"}})
	if err != nil {
		t.Fatal(err)
	}
	return mb
}

// writeSavedTorrent puts one torrent in the state the app restores at startup and returns its hash.
func writeSavedTorrent(t *testing.T, stateDir string, body []byte, paused bool, dir string) string {
	t.Helper()
	mi, err := metainfo.Load(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	hash := mi.HashInfoBytes().HexString()
	if err := os.MkdirAll(filepath.Join(stateDir, "torrents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "torrents", hash+".torrent"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	list := []savedTorrent{{Hash: hash, Paused: paused, Dir: dir}}
	b, _ := json.Marshal(list)
	if err := os.WriteFile(filepath.Join(stateDir, "torrents.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return hash
}

// The heavy torrent from the real report is restored without panicking, without holding the engine lock for long, and
// without the process dying: this is the case that used to end Sail between the engine starting and the window opening.
func TestRestoreHeavyTorrentKeepsWindowPathFree(t *testing.T) {
	stateDir, saveDir, logDir := t.TempDir(), t.TempDir(), t.TempDir()
	setAppLogDir(logDir)
	writeSavedTorrent(t, stateDir, heavyTorrentBytes(t), true, saveDir)
	e := &torrentEngine{dir: saveDir, stateDir: stateDir, local: true}
	defer e.Close()
	done := make(chan struct{})
	go func() { e.Restore(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("restoring the saved torrents did not finish, so the window would have been left waiting")
	}
	// The lock is free again: the torrent screens answer at once.
	answered := make(chan int, 1)
	go func() { answered <- len(e.List()) }()
	select {
	case n := <-answered:
		if n != 1 {
			t.Fatalf("the saved torrent was not restored: %d in the list", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the torrent list is still blocked after the restore")
	}
	log := readAppLog(logDir)
	if !strings.Contains(log, "tracker and web seed list cleaned up") {
		t.Fatalf("the tracker list was not reported as cleaned up: %s", log)
	}
}

// A saved torrent list that cannot be read is kept aside and Sail starts without torrents.
func TestRestoreCorruptTorrentList(t *testing.T) {
	stateDir, logDir := t.TempDir(), t.TempDir()
	setAppLogDir(logDir)
	if err := os.WriteFile(filepath.Join(stateDir, "torrents.json"), []byte(`[{"hash":`), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &torrentEngine{dir: t.TempDir(), stateDir: stateDir, local: true}
	defer e.Close()
	e.Restore()
	if n := len(e.List()); n != 0 {
		t.Fatalf("a broken torrent list produced %d torrents", n)
	}
	copies, _ := filepath.Glob(filepath.Join(stateDir, "torrents.json.corrupt-*"))
	if len(copies) != 1 {
		t.Fatalf("the broken torrent list was not kept aside: %v", copies)
	}
	if log := readAppLog(logDir); !strings.Contains(log, "torrents.json could not be read") {
		t.Fatalf("the log does not explain the broken torrent list: %s", log)
	}
}

// One unusable entry must not stop the others: the good torrent comes back, the bad ones are logged and skipped.
func TestRestoreSkipsBadEntries(t *testing.T) {
	stateDir, saveDir, logDir := t.TempDir(), t.TempDir(), t.TempDir()
	setAppLogDir(logDir)
	good := writeSavedTorrent(t, stateDir, heavyTorrentBytes(t), true, saveDir)
	// Add entries the loader has to survive: a hash that is not a hash, and a hash whose torrent file is missing.
	var list []savedTorrent
	raw, _ := os.ReadFile(filepath.Join(stateDir, "torrents.json"))
	json.Unmarshal(raw, &list)
	list = append(list,
		savedTorrent{Hash: "../../escape"},
		savedTorrent{Hash: strings.Repeat("ab", 20)},
	)
	b, _ := json.Marshal(list)
	if err := os.WriteFile(filepath.Join(stateDir, "torrents.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	e := &torrentEngine{dir: saveDir, stateDir: stateDir, local: true}
	defer e.Close()
	e.Restore()
	got := e.List()
	if entryFor(got, good) == nil {
		t.Fatalf("the good torrent did not survive the bad entries: %+v", got)
	}
	// The bad entries are no longer thrown away silently: each stays in the list, marked broken with its reason, so it
	// can be seen and removed instead of vanishing.
	for _, h := range []string{"../../escape", strings.Repeat("ab", 20)} {
		bad := entryFor(got, h)
		if bad == nil {
			t.Fatalf("the bad entry %q is not in the list: %+v", h, got)
		}
		if bad.Status != "error" || bad.Broken == "" {
			t.Fatalf("the bad entry %q is not marked broken: %+v", h, bad)
		}
	}
	if len(got) != 3 {
		t.Fatalf("the list should hold the good torrent and the two bad ones: %+v", got)
	}
	log := readAppLog(logDir)
	if !strings.Contains(log, "is not a torrent hash") || !strings.Contains(log, "could not be opened") {
		t.Fatalf("the bad entries are not explained in the log: %s", log)
	}
	// Removing them clears them, and a junk hash cannot reach outside the state folder.
	for _, h := range []string{"../../escape", strings.Repeat("ab", 20)} {
		e.RemoveWithReport(h, false, true)
	}
	if n := len(e.List()); n != 1 {
		t.Fatalf("the bad entries were not removed: %d left", n)
	}
}

// A panic inside a background part of the program is logged with its stack instead of ending the process silently.
func TestSafeStartupRecoversPanic(t *testing.T) {
	logDir := t.TempDir()
	setAppLogDir(logDir)
	safeStartup("a test part", func() { panic("boom") })
	log := readAppLog(logDir)
	if !strings.Contains(log, `startup part "a test part" stopped by a panic`) || !strings.Contains(log, "boom") {
		t.Fatalf("the panic was not written to the log: %s", log)
	}
}

// The tracker list of a real torrent file is repaired and capped before it reaches the engine.
func TestSanitizeTrackerTiersRepairsAndCaps(t *testing.T) {
	tiers := [][]string{{"not a url"}, {"ftp://t.example:21/announce"}, {""}}
	for i := 0; i < 60; i++ {
		tiers = append(tiers, []string{"udp://t" + strconv.Itoa(i) + ".example:6969"})
	}
	tiers = append(tiers, []string{"http://t.example:80/announce"})
	out, dropped, repaired, capped := sanitizeTrackerTiers(tiers)
	if dropped != 3 {
		t.Fatalf("expected 3 unusable addresses to be dropped, got %d", dropped)
	}
	if repaired != 40 {
		t.Fatalf("expected the first 40 addresses to be repaired with /announce, got %d", repaired)
	}
	if capped != 21 {
		t.Fatalf("expected the list to be capped, got %d over the limit", capped)
	}
	if n := trackerCount(out); n != maxTorrentTrackers {
		t.Fatalf("expected %d trackers to be kept, got %d", maxTorrentTrackers, n)
	}
	for _, tier := range out {
		for _, u := range tier {
			if !strings.HasSuffix(u, "/announce") {
				t.Fatalf("an address without an announce path reached the engine: %q", u)
			}
		}
	}
	// A list that is already fine is handed on untouched.
	clean, dropped, repaired, capped := sanitizeTrackerTiers([][]string{{"udp://tracker.example:6969/announce"}})
	if dropped+repaired+capped != 0 || len(clean) != 1 || len(clean[0]) != 1 {
		t.Fatalf("a clean tracker list was changed: %+v %d %d %d", clean, dropped, repaired, capped)
	}
}

func TestSanitizeWebseeds(t *testing.T) {
	var seeds []string
	for i := 0; i < 25; i++ {
		seeds = append(seeds, "https://seed"+strconv.Itoa(i)+".example/files/")
	}
	seeds = append(seeds, "file:///etc/passwd", "not a url")
	out, dropped := sanitizeWebseeds(seeds)
	if len(out) != maxTorrentWebseeds {
		t.Fatalf("expected %d web seeds, got %d", maxTorrentWebseeds, len(out))
	}
	if dropped != 5+2 {
		t.Fatalf("expected 7 web seeds to be dropped, got %d", dropped)
	}
}

// A v2-only torrent is refused with a readable message instead of being added without a v1 hash.
func TestV2OnlyTorrentRefused(t *testing.T) {
	logDir := t.TempDir()
	setAppLogDir(logDir)
	info := metainfo.Info{PieceLength: 16 << 10, Name: "v2-only", MetaVersion: 2}
	ib, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	body, err := bencode.Marshal(metainfo.MetaInfo{InfoBytes: ib})
	if err != nil {
		t.Fatal(err)
	}
	e := &torrentEngine{dir: t.TempDir(), stateDir: t.TempDir(), local: true}
	defer e.Close()
	if _, err := e.AddFile(body); err == nil || !strings.Contains(err.Error(), "v2-only") {
		t.Fatalf("a v2-only torrent was not refused with a readable message: %v", err)
	}
	if log := readAppLog(logDir); !strings.Contains(log, "refused: it is v2-only") {
		t.Fatalf("the refusal is not in the log: %s", log)
	}
}

// The shape check tells a v1 torrent from a v2 one, which is what the refusal above relies on.
func TestTorrentInfoShape(t *testing.T) {
	mi, err := metainfo.Load(bytes.NewReader(heavyTorrentBytes(t)))
	if err != nil {
		t.Fatal(err)
	}
	hasV1, hasV2, err := torrentInfoShape(mi)
	if err != nil || !hasV1 || hasV2 {
		t.Fatalf("the v1 fixture was read as v1=%v v2=%v (%v)", hasV1, hasV2, err)
	}
}

// A web view profile that cannot be moved aside is replaced by a fresh folder name, so the window still gets a clean
// profile instead of the same broken one run after run.
func TestWebViewProfileRetireAndFreshName(t *testing.T) {
	dir := t.TempDir()
	dataPath, startMarker := webViewProfilePaths(dir, "main")
	if !strings.HasSuffix(dataPath, "desktop-webview") || !strings.HasSuffix(startMarker, "webview-starting") {
		t.Fatalf("unexpected profile paths: %q %q", dataPath, startMarker)
	}
	if e := os.MkdirAll(filepath.Join(dataPath, "Default"), 0o700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dataPath, "Default", "Cookies"), []byte("x"), 0o600); e != nil {
		t.Fatal(e)
	}
	if !retireWebViewProfile(dataPath, "WINDOW", "test profile", time.Second) {
		t.Fatal("a free profile folder could not be retired")
	}
	if _, e := os.Stat(dataPath); !os.IsNotExist(e) {
		t.Fatalf("the profile folder is still at its old path: %v", e)
	}
	if copies, _ := filepath.Glob(dataPath + ".failed-*"); len(copies) != 1 {
		t.Fatalf("the old profile was not moved aside: %v", copies)
	}
	// The next name is fresh, and a second call after a new folder appears picks the next one again.
	first := freshWebViewProfilePath(dataPath)
	os.MkdirAll(first, 0o700)
	second := freshWebViewProfilePath(dataPath)
	if first == second {
		t.Fatalf("the same fresh profile name was picked twice: %q", first)
	}
	// A retired folder from an earlier run is cleaned up at the next start.
	if e := os.MkdirAll(dataPath+".failed-20260101-000000", 0o700); e != nil {
		t.Fatal(e)
	}
	sweepWebViewProfileLeftovers(dir)
	if left, _ := filepath.Glob(dataPath + ".failed-20260101-000000"); len(left) != 0 {
		t.Fatalf("an old retired profile folder was not removed: %v", left)
	}
}

// Adding the heavy torrent from the Add window must end with a row in the list: the same file that used to stop Sail from
// opening also has to be addable, and its 86 announce tiers must not stop it.
func TestAddHeavyTorrentReachesTheList(t *testing.T) {
	a := testApp(t)
	logDir := t.TempDir()
	setAppLogDir(logDir)
	save := t.TempDir()
	a.mu.Lock()
	a.state.NoMetaLookup = true
	a.state.Folder = save
	a.mu.Unlock()
	a.torrents = &torrentEngine{dir: save, stateDir: a.dir, local: true}
	defer a.torrents.Close()

	b64 := base64.StdEncoding.EncodeToString(heavyTorrentBytes(t))
	insp := postTorrent(a, `{"Action":"inspect","TorrentB64":"`+b64+`"}`)
	if insp.Code != 200 {
		t.Fatalf("inspect answered %d: %s", insp.Code, insp.Body.String())
	}
	var info torrentInfo
	if e := json.Unmarshal(insp.Body.Bytes(), &info); e != nil {
		t.Fatal(e)
	}
	if info.Hash == "" || len(info.Files) != 10 {
		t.Fatalf("the torrent was not read: hash %q, %d files", info.Hash, len(info.Files))
	}
	conf := postTorrent(a, `{"Action":"add-confirm","Hash":"`+info.Hash+`","Dir":"`+save+`"}`)
	if conf.Code != 200 {
		t.Fatalf("add-confirm answered %d: %s", conf.Code, conf.Body.String())
	}
	var got struct{ Torrents []torrentInfo }
	if e := json.Unmarshal(postTorrent(a, `{"Action":"list"}`).Body.Bytes(), &got); e != nil {
		t.Fatal(e)
	}
	if len(got.Torrents) != 1 || got.Torrents[0].Hash != info.Hash {
		t.Fatalf("the added torrent is not in the list: %+v", got.Torrents)
	}
}

// A torrent the engine cannot start answers with a sentence the Add window shows, and the reason reaches the log: it
// used to be a bare refusal that closed the window with nothing in the list and nothing on screen.
func TestAddConfirmRefusalIsReadable(t *testing.T) {
	a := testApp(t)
	logDir := t.TempDir()
	setAppLogDir(logDir)
	dir := t.TempDir()
	w := postTorrent(a, `{"Action":"add-confirm","Hash":"0123456789abcdef0123456789abcdef01234567","Dir":"`+dir+`"}`)
	if w.Code != 400 {
		t.Fatalf("a torrent that cannot start answered %d", w.Code)
	}
	if body := w.Body.String(); !strings.Contains(body, "not ready yet") {
		t.Fatalf("the refusal is not readable: %q", body)
	}
	if log := readAppLog(logDir); !strings.Contains(log, "the torrent could not start") {
		t.Fatalf("the refusal is not in the log: %s", log)
	}
}
