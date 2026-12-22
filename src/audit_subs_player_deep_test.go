package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/text/encoding/charmap"
)

// B8: the three services are asked in parallel under a per-service deadline. Sequentially,
// three 300 ms services (SubSource answers twice) took over a second and the first could eat
// the whole shared budget; a hanging service must not starve the others.
func TestSubtitleSearchParallelWithPerServiceDeadline(t *testing.T) {
	var hang atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hang.Load() && strings.HasPrefix(r.URL.Path, "/dl/") {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		time.Sleep(300 * time.Millisecond)
		switch r.URL.Path {
		case "/ss/movies/search":
			w.Write([]byte(`{"data":[{"movieId":7,"title":"A Movie","releaseYear":2019}]}`))
		case "/ss/subtitles":
			w.Write([]byte(`{"data":[{"subtitleId":5,"language":"English","releaseInfo":["A.Movie.2019"]}]}`))
		case "/dl/subtitles":
			w.Write([]byte(`{"status":true,"subtitles":[{"release_name":"A.Movie.2019","lang":"EN","url":"/subtitle/1.zip"}]}`))
		case "/os/subtitles":
			w.Write([]byte(`{"total_pages":1,"data":[{"attributes":{"language":"en","release":"A.Movie.2019","files":[{"file_id":9,"file_name":"x.srt"}]}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := [3]string{subSourceBase, subDLBase, openSubBase}
	defer func() { subSourceBase, subDLBase, openSubBase = old[0], old[1], old[2] }()
	subSourceBase, subDLBase, openSubBase = srv.URL+"/ss", srv.URL+"/dl", srv.URL+"/os"
	keys := subKeys{SubSource: "sskey12345", SubDL: "dlkey12345", OpenSubtitles: "oskey12345"}

	start := time.Now()
	c, err := searchSubtitles(context.Background(), keys, "A.Movie.2019.mkv", "en")
	if err != nil || len(c) != 3 {
		t.Fatalf("candidates %v err %v", c, err)
	}
	if took := time.Since(start); took > 900*time.Millisecond {
		t.Fatalf("parallel search took %v; services are still sequential", took)
	}

	oldDeadline := subServiceDeadline
	subServiceDeadline = 900 * time.Millisecond
	defer func() { subServiceDeadline = oldDeadline }()
	hang.Store(true)
	start = time.Now()
	c, err = searchSubtitles(context.Background(), keys, "A.Movie.2019.mkv", "en")
	if err != nil || len(c) != 2 {
		t.Fatalf("with SubDL hanging: candidates %v err %v", c, err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("hanging service held the search for %v past its deadline", took)
	}
}

// B16: a provider's own language field is verified; spellings of the wanted language pass,
// a named different language (including pt-BR for a pt-PT search) is dropped.
func TestSubLangMatches(t *testing.T) {
	ar, en, pt := findSubLang("ar"), findSubLang("en"), findSubLang("pt")
	for _, tc := range []struct {
		returned string
		lang     subLang
		want     bool
	}{
		{"", ar, true}, {"Arabic", ar, true}, {"AR", ar, true}, {"ara", ar, true},
		{"EN", ar, false}, {"english", ar, false},
		{"en", en, true}, {"en-US", en, true}, {"eng", en, true}, {"fr", en, false},
		{"pt-PT", pt, true}, {"pt-BR", pt, false}, {"PT", pt, true}, {"portuguese", pt, true},
	} {
		if got := subLangMatches(tc.returned, tc.lang); got != tc.want {
			t.Errorf("subLangMatches(%q, %s) = %v, want %v", tc.returned, tc.lang.Code, got, tc.want)
		}
	}
	// Arabic release names score now (Unicode words, not ASCII only).
	if subScore("فيلم.العربي.2019.mkv", "فيلم العربي") == 0 {
		t.Fatal("Arabic candidate scored zero")
	}
}

// B17/S6: format is sniffed from content, legacy encodings convert to UTF-8, an HTML error
// page and a lone binary .sub are refused instead of cached as a subtitle.
func TestSniffSubtitleFormatsAndEncodings(t *testing.T) {
	srt := "1\n00:00:01,000 --> 00:00:02,000\nHello\n"
	if ext, _, err := sniffSubtitle([]byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHi\n"), "", "en"); err != nil || ext != ".vtt" {
		t.Fatalf("vtt: %s %v", ext, err)
	}
	if ext, _, err := sniffSubtitle([]byte("[Script Info]\nTitle: x\n[Events]\nDialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,Hi\n"), "", "en"); err != nil || ext != ".ass" {
		t.Fatalf("ass: %s %v", ext, err)
	}
	if _, _, err := sniffSubtitle([]byte("<!DOCTYPE html><html>error</html>"), "", "en"); err == nil {
		t.Fatal("HTML error page accepted as a subtitle")
	}
	if _, _, err := sniffSubtitle([]byte{0, 1, 2, 3, 0, 5}, ".sub", "en"); err == nil {
		t.Fatal("binary .sub without .idx accepted")
	}
	// Windows-1256 Arabic SRT converts to the same text in UTF-8.
	arabic := "1\n00:00:01,000 --> 00:00:02,000\nمرحبا بالعالم\n"
	legacy, err := charmap.Windows1256.NewEncoder().Bytes([]byte(arabic))
	if err != nil {
		t.Fatal(err)
	}
	ext, text, err := sniffSubtitle(legacy, "", "ar")
	if err != nil || ext != ".srt" || string(text) != arabic {
		t.Fatalf("1256: ext %s err %v text %q", ext, err, text)
	}
	// UTF-16LE with BOM.
	u := utf16.Encode([]rune(srt))
	var buf bytes.Buffer
	buf.Write([]byte{0xFF, 0xFE})
	for _, c := range u {
		buf.WriteByte(byte(c))
		buf.WriteByte(byte(c >> 8))
	}
	if ext, text, err := sniffSubtitle(buf.Bytes(), "", "en"); err != nil || ext != ".srt" || string(text) != srt {
		t.Fatalf("utf16: ext %s err %v text %q", ext, err, text)
	}
	// A raw VTT answer is no longer named subtitle.srt.
	name, _, err := subFromArchiveOrText([]byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHi\n"), subQuery{}, "en")
	if err != nil || name != "subtitle.vtt" {
		t.Fatalf("raw vtt named %q err %v", name, err)
	}
}

// B17: inside a pack the wanted episode wins, and among equals the file naming the wanted
// language; a pack of other episodes yields nothing.
func TestPickSubtitleFileEpisodeAndLanguage(t *testing.T) {
	mk := func(files map[string]string) *zip.Reader {
		b := zipOf(t, files)
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		return zr
	}
	body := "1\n00:00:01,000 --> 00:00:02,000\nHi\n"
	zr := mk(map[string]string{
		"Show.S01E01.en.srt": body, "Show.S01E02.en.srt": body, "Show.S01E02.ar.srt": body,
	})
	name, _, err := pickSubtitleFile(zr, subQuery{Season: 1, Episode: 2}, "ar")
	if err != nil || name != "Show.S01E02.ar.srt" {
		t.Fatalf("picked %q err %v", name, err)
	}
	zr = mk(map[string]string{"Show.S01E01.srt": body, "Show.S01E03.srt": body})
	if _, _, err := pickSubtitleFile(zr, subQuery{Season: 1, Episode: 2}, "en"); err == nil {
		t.Fatal("another episode's subtitle was picked")
	}
}

// B13: word boundaries, empty titles, and kind penalty.
func TestTitleScoreWordBoundaries(t *testing.T) {
	if got := titleScore("Up", 2009, metaCandidate{Title: "Upstairs", Year: "2009"}); got >= metaGoodScore {
		t.Fatalf("Up vs Upstairs scored %d, a good match", got)
	}
	if got := titleScore("Up", 2009, metaCandidate{Title: "Up", Year: "2009"}); got != 130 {
		t.Fatalf("exact+year scored %d", got)
	}
	if got := titleScore("Dune", 0, metaCandidate{Title: ""}); got != -1 {
		t.Fatalf("empty candidate scored %d", got)
	}
	if got := titleScore("Dune Part", 0, metaCandidate{Title: "Dune"}); got != 70 {
		t.Fatalf("word-boundary prefix scored %d", got)
	}
	// The film must not beat the series for an episode file.
	film := titleScoreKind("Show", 0, metaCandidate{Title: "Show", Kind: "movie"}, "series")
	series := titleScoreKind("Show", 0, metaCandidate{Title: "Show Returns", Kind: "series"}, "series")
	if film >= series {
		t.Fatalf("wrong-kind exact %d beat right-kind prefix %d", film, series)
	}
}

// B10: success TTL and key-set staleness; a manual pick is exempt.
func TestMetaEntryStale(t *testing.T) {
	now := time.Now()
	fresh := &metaCacheEntry{Meta: &mediaMeta{Title: "X"}, Keys: "tmdb", Updated: now}
	if metaEntryStale(fresh, "tmdb", now) {
		t.Fatal("fresh record stale")
	}
	if !metaEntryStale(fresh, "tmdb,fanart", now) {
		t.Fatal("adding a Fanart key did not stale the record")
	}
	if metaEntryStale(fresh, "", now) {
		t.Fatal("removing keys staled the record")
	}
	old := &metaCacheEntry{Meta: &mediaMeta{Title: "X"}, Updated: now.Add(-metaSuccessTTL - time.Hour)}
	if !metaEntryStale(old, "", now) {
		t.Fatal("record past TTL not stale")
	}
	manual := &metaCacheEntry{Meta: &mediaMeta{Title: "X"}, Manual: true, Updated: now.Add(-365 * 24 * time.Hour)}
	if metaEntryStale(manual, "tmdb,fanart", now) {
		t.Fatal("manual pick went stale")
	}
	if got := metaKeySet(metaKeys{TMDB: "k", Fanart: "k"}); got != "tmdb,fanart" {
		t.Fatalf("key set %q", got)
	}
}

// B12: artwork allowlist parsing and redirect re-validation.
func TestMetaImageAllowlistAndRedirects(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://image.tmdb.org/t/p/w500/x.jpg":     true,
		"https://image.tmdb.org:443/x.jpg":          true,
		"https://image.tmdb.org@evil.example/x.jpg": false,
		"https://image.tmdb.org:8443/x.jpg":         false,
		"http://image.tmdb.org/x.jpg":               false,
		"https://evil.example/x.jpg":                false,
		"https://sub.image.tmdb.org/x.jpg":          false,
		"https://images.metahub.space/poster/x.jpg": true,
	} {
		if got := metaImageHostOK(raw); got != want {
			t.Errorf("metaImageHostOK(%q) = %v, want %v", raw, got, want)
		}
	}
	req := func(raw string) *http.Request {
		u, _ := url.Parse(raw)
		return &http.Request{URL: u}
	}
	if err := metaArtRedirect(req("https://image.tmdb.org/other.jpg"), nil); err != nil {
		t.Fatalf("allowed redirect refused: %v", err)
	}
	if err := metaArtRedirect(req("https://evil.example/x.jpg"), nil); err == nil {
		t.Fatal("redirect off the allowlist accepted")
	}
	if err := metaArtRedirect(req("http://image.tmdb.org/x.jpg"), nil); err == nil {
		t.Fatal("https downgrade redirect accepted")
	}
	// The fetch door itself refuses a non-allowlisted host without any network.
	if err := metaImageFetch(context.Background(), t.TempDir(), "https://evil.example/x.jpg"); err == nil {
		t.Fatal("metaImageFetch fetched a non-allowlisted host")
	}
}

// S5: deterministic cache extension, and one download for concurrent picks of the same row.
func TestSubtitleCacheDeterministicAndSingleflight(t *testing.T) {
	dir := t.TempDir()
	for _, ext := range []string{".vtt", ".ass", ".srt"} {
		if err := os.WriteFile(filepath.Join(dir, "base"+ext), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 20; i++ {
		if got := cachedSubtitle(dir, "base"); !strings.HasSuffix(got, ".srt") {
			t.Fatalf("cache pick %q is not deterministic .srt", got)
		}
	}

	a := testApp(t)
	var downloads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		time.Sleep(200 * time.Millisecond)
		w.Write(zipOf(t, map[string]string{"m.srt": "1\n00:00:01,000 --> 00:00:02,000\nHi\n"}))
	}))
	defer srv.Close()
	old := subDLDownload
	defer func() { subDLDownload = old }()
	subDLDownload = srv.URL
	hash := "3123456789abcdef0123456789abcdef01234567"
	setSubSession(hash, &subSession{File: "A.Movie.2019.mkv", Cands: []subCand{
		{Service: "subdl", ID: "/subtitle/1.zip", Name: "A.Movie.2019", Lang: "en"},
	}})
	var wg sync.WaitGroup
	paths := make([]string, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			paths[i], errs[i] = a.fetchSubtitleFile(context.Background(), hash, 0)
		}(i)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || paths[0] == "" || paths[0] != paths[1] {
		t.Fatalf("paths %v errs %v", paths, errs)
	}
	if downloads.Load() != 1 {
		t.Fatalf("concurrent picks downloaded %d times, want 1", downloads.Load())
	}
	if b, err := os.ReadFile(paths[0]); err != nil || !strings.Contains(string(b), "Hi") {
		t.Fatalf("cached file %q err %v", b, err)
	}
}

// S1: after the first search the list keeps filling for a few rounds, appending only new rows.
func TestSubtitleListKeepsFillingDuringPlayback(t *testing.T) {
	withPlayerDir(t)
	a := testApp(t)
	saveSubKeys(a.dir, subKeys{SubDL: "dlkey12345"})
	oldSearch := searchSubtitles
	defer func() { searchSubtitles = oldSearch }()
	var calls atomic.Int32
	searchSubtitles = func(ctx context.Context, keys subKeys, file, lang string) ([]subCand, error) {
		n := calls.Add(1)
		return []subCand{{Service: "subdl", ID: fmt.Sprintf("/subtitle/%d.zip", n),
			Name: fmt.Sprintf("A.Movie.2019.v%d", n), Lang: lang}}, nil
	}
	oldCmd := playerCommandFn
	defer func() { playerCommandFn = oldCmd }()
	playerCommandFn = func(args ...string) {}
	oldInterval, oldRounds := subRefreshInterval, subRefreshRounds
	subRefreshInterval, subRefreshRounds = 10*time.Millisecond, 2
	defer func() { subRefreshInterval, subRefreshRounds = oldInterval, oldRounds }()

	hash := "4123456789abcdef0123456789abcdef01234567"
	a.streamSubtitlesLive(hash, "A.Movie.2019.mkv", []string{"English"}, nil)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, cands, ok := subSessionSnapshot(hash); ok && len(cands) >= 3 {
			// Let the refresh goroutine finish its last write before the deferred
			// global restores run (race detector).
			time.Sleep(200 * time.Millisecond)
			return // first search + two refresh rounds appended
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, cands, _ := subSessionSnapshot(hash)
	t.Fatalf("list did not keep filling: %d row(s) after %d searches", len(cands), calls.Load())
}

// P4/P7/P10/P13 Lua structure (no Lua interpreter or mpv here; behaviour needs a Windows run).
func TestPlayerLuaDeepFixes(t *testing.T) {
	skin, ctrl := mpvSkinLua, mpvLuaScript
	for _, want := range []string{
		"ass_escape(str)", "utf8_cut(", // P13 escape at the text door + UTF-8 truncation
		"SKIP_STEPS = {5, 10, 20, 30}", "Shift+LEFT", "do_skip(-1, 15)", // P7
		"show_video_info()", "show_stream_info()", "sail-aspect-sync", // P4 handlers
		`{name = "1:1", id = "ar:1:1"}`, // aspect panel matches the A-key cycle
	} {
		if !strings.Contains(skin, want) {
			t.Errorf("skin missing %q", want)
		}
	}
	for _, dead := range []string{"sail-video-info", "sail-stream-info", "sail-open-settings", "more:settings"} {
		if strings.Contains(skin, dead) {
			t.Errorf("skin still sends dead message %q", dead)
		}
	}
	for _, want := range []string{
		`register_script_message("sail-aspect-set"`, // P4 aspect-set handled
		"sail-aspect-sync",                          // A key tells the panel
		"track_exists(m.sid",                        // P10 guarded track restore
	} {
		if !strings.Contains(ctrl, want) {
			t.Errorf("controls missing %q", want)
		}
	}
	if strings.Contains(ctrl, "ep_mem[url] = nil") {
		t.Error("P10: hop still deletes the target episode's resume memory")
	}
}
