package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

// subDLServer answers a SubDL search with these release names for the asked language and counts every file
// download, so a test can prove that a search asked for no file and that a pick asked for exactly one.
func subDLServer(t *testing.T, names []string, downloads *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dl/subtitles" {
			l := r.URL.Query().Get("languages")
			var items []string
			for i, n := range names {
				items = append(items, `{"release_name":"`+n+`","lang":"`+l+`","url":"/subtitle/`+l+`-`+strconv.Itoa(i)+`.zip"}`)
			}
			w.Write([]byte(`{"status":true,"subtitles":[` + strings.Join(items, ",") + `]}`))
			return
		}
		*downloads = *downloads + 1
		w.Write(zipOf(t, map[string]string{"m.srt": "hello"}))
	}))
}

// useSubDLServer points the SubDL client at srv for one test and saves a key, so a search has something to ask.
func useSubDLServer(t *testing.T, a *App, srv *httptest.Server) {
	t.Helper()
	oldA, oldB := subDLBase, subDLDownload
	t.Cleanup(func() { subDLBase, subDLDownload = oldA, oldB })
	subDLBase, subDLDownload = srv.URL+"/dl", srv.URL
	saveSubKeys(a.dir, subKeys{SubDL: "dlkey12345"})
}

// A result is downloaded when it is picked, not before, and picking the same row again costs nothing.
func TestPickingAResultDownloadsOnceThenServesTheCache(t *testing.T) {
	a := testApp(t)
	downloads := 0
	srv := subDLServer(t, []string{"A.Movie.2019.1080p.WEB-DL-GRP.ar"}, &downloads)
	defer srv.Close()
	useSubDLServer(t, a, srv)
	hash := "3123456789abcdef0123456789abcdef01234567"
	if c, note := a.subtitleCandidates(hash, "A.Movie.2019.1080p.mkv"); len(c) != 1 || note != "" {
		t.Fatalf("search: %d %q", len(c), note)
	}
	if downloads != 0 {
		t.Fatalf("the search downloaded %d file(s)", downloads)
	}
	p, err := a.fetchSubtitleFile(context.Background(), hash, 0)
	if err != nil || p == "" {
		t.Fatalf("first pick: %q %v", p, err)
	}
	if downloads != 1 {
		t.Fatalf("first pick downloaded %d file(s), want 1", downloads)
	}
	if b, _ := os.ReadFile(p); string(b) != "hello" {
		t.Fatalf("the picked file is wrong: %q", b)
	}
	p2, err := a.fetchSubtitleFile(context.Background(), hash, 0)
	if err != nil || p2 != p {
		t.Fatalf("second pick: %q %v (want the cached %q)", p2, err, p)
	}
	if downloads != 1 {
		t.Fatalf("picking the same row again downloaded %d file(s) in total, want 1", downloads)
	}
}

// A subtitle that was downloaded before still works with no keys and no provider: the file on disk is enough.
func TestACachedSubtitleIsServedWithNoProvider(t *testing.T) {
	a := testApp(t)
	downloads := 0
	srv := subDLServer(t, []string{"A.Movie.2019.1080p.WEB-DL-GRP.ar"}, &downloads)
	useSubDLServer(t, a, srv)
	hash := "4123456789abcdef0123456789abcdef01234567"
	if c, _ := a.subtitleCandidates(hash, "A.Movie.2019.1080p.mkv"); len(c) != 1 {
		t.Fatal("search found nothing")
	}
	p, err := a.fetchSubtitleFile(context.Background(), hash, 0)
	if err != nil {
		t.Fatal(err)
	}
	srv.Close()
	saveSubKeys(a.dir, subKeys{})
	got, err := a.fetchSubtitleFile(context.Background(), hash, 0)
	if err != nil || got != p {
		t.Fatalf("offline pick: %q %v (want %q)", got, err, p)
	}
	if b, _ := os.ReadFile(got); string(b) != "hello" {
		t.Fatal("the cached file lost its content")
	}
}

// The panel groups results under their language row, in the order the search ranked them, with the result's own
// name so two results for one language can be told apart.
func TestSubtitleResultsAreGroupedByLanguageWithTheirNames(t *testing.T) {
	a := testApp(t)
	downloads := 0
	srv := subDLServer(t, []string{"A.Movie.2019.1080p.WEB-DL-GRP.ar", "A.Movie.2019.720p.HDTV-OTH.ar", "A.Movie.2019.1080p.WEB-DL-GRP.en"}, &downloads)
	defer srv.Close()
	useSubDLServer(t, a, srv)
	a.mu.Lock()
	a.state.TorrentCfg.SubLang, a.state.TorrentCfg.SubLang2 = "ar", "en"
	a.mu.Unlock()
	hash := "5123456789abcdef0123456789abcdef01234567"
	// The server answers every language it is asked for with the same three names, so each language row holds
	// three results and the two languages are kept apart.
	if c, note := a.subtitleCandidates(hash, "A.Movie.2019.1080p.mkv"); len(c) != 6 || note != "" {
		t.Fatalf("search: %d %q", len(c), note)
	}
	ss := getSubSession(hash)
	online := subOnlineFromSession(ss)
	if len(online) != 2 {
		t.Fatalf("results landed under %d languages: %v", len(online), online)
	}
	// Every row carries the result's own name, and the rows of one language keep the order the search ranked
	// them in, so the best match is the first row under the language.
	for _, lg := range []string{"Arabic", "English"} {
		rows := online[lg]
		if len(rows) != 3 {
			t.Fatalf("%s rows: %+v", lg, rows)
		}
		var want []string
		for _, c := range ss.Cands {
			if subLangDisplay[strings.ToLower(c.Lang)] == lg {
				want = append(want, c.Name)
			}
		}
		for i, r := range rows {
			if r.Name == "" || strings.HasPrefix(r.Name, "Online") {
				t.Fatalf("a row without the result's own name: %+v", r)
			}
			if i < len(want) && r.Name != want[i] {
				t.Fatalf("%s row %d is %q, want the search order %q", lg, i, r.Name, want[i])
			}
		}
	}
}

// One row per distinct subtitle: the same provider, language, provider id and name is one row, a different
// upload carrying the same name is its own row, and a result with no name is dropped rather than shown as a
// blank line.
func TestDedupeSubCandsDropsRepeatsAndUnnamed(t *testing.T) {
	in := []subCand{
		{Service: "subdl", Lang: "ar", Name: "Movie.2019.ar.one", ID: "1"},
		{Service: "subdl", Lang: "ar", Name: "Movie.2019.ar.one", ID: "9"},
		{Service: "subdl", Lang: "ar", Name: "   "},
		{Service: "subdl", Lang: "ar", Name: ""},
		{Service: "subsource", Lang: "ar", Name: "Movie.2019.ar.one"},
		{Service: "subdl", Lang: "en", Name: "Movie.2019.ar.one"},
	}
	got := dedupeSubCands(in)
	if len(got) != 4 {
		t.Fatalf("kept %d rows: %+v", len(got), got)
	}
	if got[0].ID != "1" || got[1].ID != "9" {
		t.Fatalf("same name, different provider id must both stay, got %+v", got)
	}
	if got[2].Service != "subsource" || got[3].Lang != "en" {
		t.Fatalf("a different provider or language is a different subtitle: %+v", got)
	}
}
