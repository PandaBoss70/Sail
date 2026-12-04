package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// Fifteen results come back for each language: two per language are loaded, ten per language are listed.
func TestAutoSubtitlesListTenPerSitePerLanguage(t *testing.T) {
	a := testApp(t)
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
	subs, n, note := a.autoSubtitles(hash, "A.Movie.2019.1080p.mkv")
	if note != "" || n != 30 || len(subs) != 6 {
		t.Fatalf("subs %d total %d note %q", len(subs), n, note)
	}
	s := getSubSession(hash)
	if s == nil || len(s.Cands) != 30 {
		t.Fatal("session should list ten per language")
	}
	dir := t.TempDir()
	writeMpvSubList(dir, s.Cands, subs)
	raw, _ := os.ReadFile(dir + "/sail-subs.txt")
	b := string(raw)
	if lines := strings.Count(b, "\n"); lines != 6+24 {
		t.Fatalf("list lines %d", lines)
	}
}
