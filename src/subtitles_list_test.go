package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// Fifteen results come back for each language: every one is listed and none is downloaded. The panel shows the
// rows; a file is fetched only when the user picks one.
func TestSubtitleSearchListsEveryResultWithoutDownloading(t *testing.T) {
	a := testApp(t)
	downloads := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dl/subtitles" {
			l := r.URL.Query().Get("languages")
			var items []string
			for i := 1; i <= 15; i++ {
				items = append(items, fmt.Sprintf(`{"release_name":"A.Movie.2019.%s.v%d","lang":"%s","url":"/subtitle/%s%d.zip"}`, l, i, l, l, i))
			}
			w.Write([]byte(`{"status":true,"subtitles":[` + strings.Join(items, ",") + `]}`))
			return
		}
		downloads++
		w.Write(zipOf(t, map[string]string{"m.srt": "hello"}))
	}))
	defer srv.Close()
	oldA, oldB := subDLBase, subDLDownload
	defer func() { subDLBase, subDLDownload = oldA, oldB }()
	subDLBase, subDLDownload = srv.URL+"/dl", srv.URL
	saveSubKeys(a.dir, subKeys{SubDL: "dlkey12345"})
	a.mu.Lock()
	a.state.TorrentCfg.SubLang, a.state.TorrentCfg.SubLang2, a.state.TorrentCfg.SubLang3 = "ar", "en", "fr"
	a.mu.Unlock()
	hash := "1123456789abcdef0123456789abcdef01234567"
	cands, note := a.subtitleCandidates(hash, "A.Movie.2019.1080p.mkv")
	if note != "" || len(cands) != 45 {
		t.Fatalf("candidates %d note %q", len(cands), note)
	}
	if downloads != 0 {
		t.Fatalf("the search downloaded %d file(s); it must download none", downloads)
	}
	s := getSubSession(hash)
	if s == nil || len(s.Cands) != 45 {
		t.Fatal("session should list every result")
	}
	dir := t.TempDir()
	writeMpvSubList(dir, s.Cands, nil)
	raw, _ := os.ReadFile(dir + "/sail-subs.txt")
	if lines := strings.Count(string(raw), "\n"); lines != 45 {
		t.Fatalf("list lines %d", lines)
	}
}

// SubDL answers 30 results on page 1 and 7 on page 2: both pages are read. A refresh adds only what is new.
func TestSubDLPagesAndRefreshAppendsOnly(t *testing.T) {
	a := testApp(t)
	pages := 0
	extra := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pages++
		n := 30
		if r.URL.Query().Get("page") == "2" {
			n = 7
			if extra {
				n = 9
			}
		}
		var items []string
		for i := 1; i <= n; i++ {
			items = append(items, fmt.Sprintf(`{"release_name":"A.Movie.2019.p%s.v%d","lang":"EN","url":"/subtitle/p%s%d.zip"}`, r.URL.Query().Get("page"), i, r.URL.Query().Get("page"), i))
		}
		w.Write([]byte(`{"status":true,"subtitles":[` + strings.Join(items, ",") + `]}`))
	}))
	defer srv.Close()
	oldA, oldB := subDLBase, subDLDownload
	defer func() { subDLBase, subDLDownload = oldA, oldB }()
	subDLBase, subDLDownload = srv.URL+"/dl", srv.URL
	saveSubKeys(a.dir, subKeys{SubDL: "dlkey12345"})
	hash := "2123456789abcdef0123456789abcdef01234567"
	setSubSession(hash, &subSession{File: "A.Movie.2019.mkv"})
	if n := a.refreshSubtitleList(hash, "A.Movie.2019.mkv", []string{"en"}); n != 37 {
		t.Fatalf("first refresh added %d, want 37 (2 pages)", n)
	}
	extra = true
	if n := a.refreshSubtitleList(hash, "A.Movie.2019.mkv", []string{"en"}); n != 2 {
		t.Fatalf("second refresh added %d, want only the 2 new", n)
	}
	if got := len(getSubSession(hash).Cands); got != 39 {
		t.Fatalf("list holds %d", got)
	}
}
