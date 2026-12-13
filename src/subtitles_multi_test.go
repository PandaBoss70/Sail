package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestSubtitleSearchSeveralLanguagesListsAll(t *testing.T) {
	a := testApp(t)
	mode := "ok"
	downloads := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dl/subtitles" {
			switch mode {
			case "error":
				http.Error(w, "boom", 500)
				return
			case "none":
				w.Write([]byte(`{"status":true,"subtitles":[]}`))
				return
			}
			l := r.URL.Query().Get("languages")
			var items []string
			for i := 1; i <= 4; i++ {
				items = append(items, `{"release_name":"A.Movie.2019.`+l+`.v`+string(rune('0'+i))+`","lang":"`+l+`","url":"/subtitle/`+l+string(rune('0'+i))+`.zip"}`)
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
	hash := "0123456789abcdef0123456789abcdef01234567"
	cands, note := a.subtitleCandidates(hash, "A.Movie.2019.1080p.mkv")
	if note != "" || len(cands) != 12 {
		t.Fatalf("candidates %d note %q", len(cands), note)
	}
	got := []string{}
	for _, c := range cands {
		got = append(got, c.Lang+"/"+c.Service)
	}
	if strings.Join(got, ",") != "ar/subdl,ar/subdl,ar/subdl,ar/subdl,en/subdl,en/subdl,en/subdl,en/subdl,fr/subdl,fr/subdl,fr/subdl,fr/subdl" {
		t.Fatal(got)
	}
	if downloads != 0 {
		t.Fatalf("the search downloaded %d file(s); it must download none", downloads)
	}
	if s := getSubSession(hash); s == nil || len(s.Cands) != 12 {
		t.Fatal("session should keep every result for the panel")
	}
	mode = "none"
	if _, note := a.subtitleCandidates(hash, "A.Movie.2019.1080p.mkv"); note != "none" {
		t.Fatal(note)
	}
	mode = "error"
	if _, note := a.subtitleCandidates(hash, "A.Movie.2019.1080p.mkv"); note != "error" {
		t.Fatal(note)
	}
	// Duplicate and invalid extra languages are ignored.
	mode = "ok"
	a.mu.Lock()
	a.state.TorrentCfg.SubLang2, a.state.TorrentCfg.SubLang3 = "ar", "zz"
	a.mu.Unlock()
	if c, _ := a.subtitleCandidates(hash, "A.Movie.2019.1080p.mkv"); len(c) != 4 {
		t.Fatal("duplicate/invalid language searched", len(c))
	}
}

func TestMpvSubListFile(t *testing.T) {
	dir := t.TempDir()
	writeMpvSubList(dir, []subCand{{Service: "subsource", Name: "a|b\nc", Lang: "ar"}, {Service: "subdl", Name: "second", Lang: "en"}, {Service: "opensubtitles", Name: "third", Lang: "fr"}}, []autoSub{{Path: dir + "/x.srt", Lang: "ar", Service: "subsource"}})
	b, _ := readFileString(dir + "/sail-subs.txt")
	lines := strings.Split(strings.TrimSpace(b), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "A\t") || !strings.HasSuffix(lines[0], "\tar\tSubSource") || !strings.HasPrefix(lines[1], "1\tSubDL\ten\t") || !strings.HasPrefix(lines[2], "2\tOpenSubtitles\tfr\t") {
		t.Fatalf("%q", lines)
	}
}

func readFileString(p string) (string, error) {
	b, e := os.ReadFile(p)
	return string(b), e
}
