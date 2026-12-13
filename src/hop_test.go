package main

// The hop between episodes, end to end: the address an arrow opens, what the stream does with it, and the one
// episode a hover card is allowed to describe.

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The arrows open the neighbour's own address. They used to open torrent-stream-next, which moves the stream one
// file further on every request: the player asks for the address it was given more than once for one load, so a
// single click walked the pack, the range from the episode before was applied to a different file (416 "invalid
// range: failed to overlap"), the stream served 0 KB for 22 s and the player exited.
func TestNeighbourAddressesAreTheFilesOwn(t *testing.T) {
	dir := withPlayerDir(t)
	argsOut := filepath.Join(t.TempDir(), "player-args.txt")
	fakePlayer(t)
	t.Setenv("ZZ_PN_SRC", filepath.Join(dir, "sail-pn.json"))
	t.Setenv("ZZ_PN_OUT", filepath.Join(t.TempDir(), "player-saw-pn.json"))
	t.Setenv("ZZ_ARGS_OUT", argsOut)

	a, e, h, names := pnPack(t)
	cur := indexOf(names, "Show.E1.mkv")
	next := indexOf(names, "Show.E2.mkv") // the neighbour of the first episode
	if err := a.watchTorrent(h, cur, false, "x"); err != nil {
		t.Fatal(err)
	}
	_ = e
	var raw []byte
	var err error
	for i := 0; i < 200; i++ {
		if raw, err = os.ReadFile(argsOut); err == nil && len(raw) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("the stand-in player never recorded its arguments: %v", err)
	}
	args := string(raw)
	if strings.Contains(args, "torrent-stream-next") {
		t.Fatalf("an arrow still opens the route that moves the stream on every request: %s", args)
	}
	want := "sail-next=http://127.0.0.1:1/tok/torrent-stream/" + h + "/" + strconv.Itoa(next)
	if !strings.Contains(args, want) {
		t.Fatalf("the next arrow does not open the neighbour's own address %q: %s", want, args)
	}
	if strings.Contains(args, "sail-prev=http://") {
		t.Fatalf("the first episode has no previous episode to open: %s", args)
	}
}

// The neighbour's own address is served: the request itself moves the stream to that file, starts its download
// and leaves the arrows, the cards and the panel on the new episode. Asking again for the same address changes
// nothing, which is what stops the player's second request from walking the pack.
func TestHopServesTheFileItsAddressNames(t *testing.T) {
	dir := withPlayerDir(t)
	a, e, h, names := pnPack(t)
	cur := indexOf(names, "Show.E1.mkv")
	next := indexOf(names, "Show.E3.mkv")
	e.mu.Lock()
	e.streams = map[string]*torrentStreamState{h: {File: cur}}
	e.mu.Unlock()

	route := "torrent-stream/" + h + "/" + strconv.Itoa(next)
	get := func(rng string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/tok/"+route, nil)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		a.torrentStreamHTTP(rr, req, route)
		return rr
	}
	// A request that starts past the end is answered before any byte is read, so this reaches the hop without
	// needing the torrent to deliver data: what the hop did is what is being checked here.
	if rr := get("bytes=999999999-"); rr.Code != 416 {
		t.Fatalf("the hop was not served: %d %s", rr.Code, rr.Body.String())
	}
	if got := a.playingFileIndex(h); got != next {
		t.Fatalf("the stream did not move to the file the address names: %d, wanted %d", got, next)
	}
	// the player asks again for the address it holds; that must not move the stream a second time
	if rr := get("bytes=999999999-"); rr.Code != 416 {
		t.Fatalf("the second request for the same address failed: %d", rr.Code)
	}
	if got := a.playingFileIndex(h); got != next {
		t.Fatalf("a repeated request walked the pack: %d, wanted %d", got, next)
	}
	// the arrows and their cards follow the file that is playing now
	b, err := os.ReadFile(filepath.Join(dir, "sail-pn.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "/"+strconv.Itoa(next)) {
		t.Fatalf("sail-pn.json does not describe the episode now playing: %s", b)
	}
	// a file that is not a video of this torrent is not a hop
	bad := "torrent-stream/" + h + "/" + strconv.Itoa(len(names)+3)
	rr := httptest.NewRecorder()
	a.torrentStreamHTTP(rr, httptest.NewRequest("GET", "/tok/"+bad, nil), bad)
	if rr.Code != 404 {
		t.Fatalf("a file this torrent does not hold was served: %d", rr.Code)
	}
}

// A range that starts past the end of the file is a real answer, not the reader's read error: the player is told
// what the file's length is and can start over instead of dying on it.
func TestRangePastTheEndIsAnswered(t *testing.T) {
	withPlayerDir(t)
	a, e, h, names := pnPack(t)
	cur := indexOf(names, "Show.E2.mkv")
	e.mu.Lock()
	e.streams = map[string]*torrentStreamState{h: {File: cur}}
	e.mu.Unlock()
	route := "torrent-stream/" + h + "/" + strconv.Itoa(cur)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/tok/"+route, nil)
	req.Header.Set("Range", "bytes=621216880-")
	a.torrentStreamHTTP(rr, req, route)
	if rr.Code != 416 {
		t.Fatalf("a range past the end answered %d, wanted 416", rr.Code)
	}
	if cr := rr.Header().Get("Content-Range"); !strings.HasPrefix(cr, "bytes */") {
		t.Fatalf("no Content-Range telling the player the length: %q", cr)
	}
}

// One card describes one episode: the file that arrow plays, its own marker, and metadata only when the metadata
// is that same episode.
func TestCardNeverNamesTwoEpisodes(t *testing.T) {
	a := testApp(t)
	h := "0123456789abcdef0123456789abcdef01234567"
	metaCacheWrite(a.dir, h, &metaCacheEntry{Query: "Reacher", Meta: &mediaMeta{
		Title: "Reacher",
		Episodes: []metaEpisode{
			{Season: 4, Episode: 2, Name: "Cage Fight", Overview: "Two."},
			{Season: 4, Episode: 5, Name: "Fifth", Overview: "Five."},
		},
	}})
	// the file's own episode: its metadata is the card's
	title, plot := a.cardMeta(h, "Reacher.S04E05.Cage.Fight.1080p.WEB.x265-NeoNoir.mkv", "S04E05")
	if title != "Fifth" || plot != "Five." {
		t.Fatalf("the card lost its own episode: %q / %q", title, plot)
	}
	// metadata that describes a different episode than the file's own marker is dropped, never drawn beside it
	title, plot = a.cardMeta(h, "Reacher.S04E02.Cage.Fight.1080p.WEB.x265-NeoNoir.mkv", "S04E05")
	if title != "" || plot != "" {
		t.Fatalf("another episode's metadata was kept: %q / %q", title, plot)
	}
}

// Whatever the pack's file names are, the card's episode label is the marker of the file the arrow plays, and its
// position is that file's place in the pack. A misnamed pack shows one episode number, not two.
func TestCardLabelIsTheFilesOwnMarker(t *testing.T) {
	a, _, h, names := pnPack(t)
	for _, cur := range names {
		idx := indexOf(names, cur)
		x := playerExtra{}
		a.pnOrder(&x, h, idx)
		if x.NextName != "" {
			if x.NextEp != episodeLabel(x.NextName) {
				t.Fatalf("next card: %q is not the marker of %q", x.NextEp, x.NextName)
			}
			if x.NextPos < 1 || x.NextPos > x.VidCount {
				t.Fatalf("next position %d is outside a pack of %d", x.NextPos, x.VidCount)
			}
		}
		if x.PrevName != "" && x.PrevEp != episodeLabel(x.PrevName) {
			t.Fatalf("previous card: %q is not the marker of %q", x.PrevEp, x.PrevName)
		}
	}
}

// The card re-reads the whole file when it opens. Reading only the episode text from a newer file while the name
// and the position stayed from the older one is how one card came to describe two episodes at once.
func TestHoverCardReadsTheWholeFile(t *testing.T) {
	if !strings.Contains(mpvSkinLua, "local function refresh_thumb_paths()\n  if state.demo then return end\n  if saildir() then read_prevnext() end\nend") {
		t.Fatal("a card that opens no longer re-reads the whole neighbour file")
	}
	if strings.Contains(mpvSkinLua, "re-read the frame paths when a card opens") {
		t.Fatal("the card still copies single fields out of the file instead of reading it whole")
	}
	// a card with no frame and no still names its episode instead of leaving an empty box
	if !strings.Contains(mpvSkinLua, "local ph = (ep ~= \"\") and ep or \"Preview\"") {
		t.Fatal("an empty card frame is still drawn blank")
	}
}

// A pack being streamed has nothing of the neighbour on disk, so the card's picture is the episode's own still.
func TestStillFillsTheCardWhenNothingIsDownloaded(t *testing.T) {
	dir := withPlayerDir(t)
	a, _, h, names := pnPack(t)
	cur := indexOf(names, "Show.E2.mkv")
	prev := indexOf(names, "Show.E1.mkv")
	url := "https://img.example.invalid/still-S01E01.jpg"
	cache := metaArtworkPath(a.dir, url)
	if err := os.MkdirAll(filepath.Dir(cache), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache, []byte("jpeg bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache+".bgra", make([]byte, 4*4*4), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache+".json", []byte(`{"w":4,"h":4}`), 0o600); err != nil {
		t.Fatal(err)
	}
	metaCacheWrite(a.dir, h, &metaCacheEntry{Query: "Show", Meta: &mediaMeta{
		Title:    "Show",
		Episodes: []metaEpisode{{Season: 1, Episode: 1, Name: "One", Thumbnail: url}},
	}})
	a.capturePnThumbs(h, cur)
	if got := a.siblingThumb(h, prev); got == "" {
		t.Fatalf("the card has no picture for the neighbour: %q", got)
	}
	if got := a.siblingThumb(h, prev); got != thumbCachePath(dir, h, prev) {
		t.Fatalf("the still landed somewhere the card does not read: %q", got)
	}
}
