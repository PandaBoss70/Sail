package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseSubQuery(t *testing.T) {
	cases := []struct {
		in   string
		want subQuery
	}{
		{"Show.Name.S02E10.1080p.WEB-DL.x264-GRP.mkv", subQuery{"Show Name", 0, 2, 10}},
		{"Some Movie (2019) 1080p BluRay x265.mkv", subQuery{"Some Movie", 2019, 0, 0}},
		{"dir/The.Matrix.1999.720p.mkv", subQuery{"The Matrix", 1999, 0, 0}},
		{"Dark 1x05 Title.mkv", subQuery{"Dark", 0, 1, 5}},
		{"Just.A.Name.1080p.WEBRip.mkv", subQuery{"Just A Name", 0, 0, 0}},
	}
	for _, c := range cases {
		if got := parseSubQuery(c.in); got != c.want {
			t.Errorf("%q: got %+v want %+v", c.in, got, c.want)
		}
	}
}

func TestSubKeysSealedAndNeverReturned(t *testing.T) {
	a := testApp(t)
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		a.torrentRoute(w, httptest.NewRequest("POST", "/api/torrents", strings.NewReader(body)))
		return w
	}
	if w := post(`{"Action":"sub-key-set","Service":"subsource","Key":"abcDEF12345-xyz"}`); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := post(`{"Action":"sub-key-set","Service":"subdl","Key":"bad key with spaces!"}`); w.Code != 400 {
		t.Fatal("invalid key accepted")
	}
	if w := post(`{"Action":"sub-key-set","Service":"nope","Key":"abcdefgh1234"}`); w.Code != 400 {
		t.Fatal("unknown service accepted")
	}
	w := post(`{"Action":"sub-keys"}`)
	if strings.Contains(w.Body.String(), "abcDEF") || !strings.Contains(w.Body.String(), `"subsource":true`) || !strings.Contains(w.Body.String(), `"subdl":false`) {
		t.Fatalf("keys answer: %s", w.Body.String())
	}
	if k := loadSubKeys(a.dir); k.SubSource != "abcDEF12345-xyz" {
		t.Fatal("key not stored")
	}
	post(`{"Action":"sub-key-set","Service":"subsource","Key":""}`)
	if loadSubKeys(a.dir).SubSource != "" {
		t.Fatal("key not removed")
	}
}

func zipOf(t *testing.T, files map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, c := range files {
		f, _ := zw.Create(n)
		f.Write([]byte(c))
	}
	zw.Close()
	return buf.Bytes()
}

func TestSearchAndDownloadAllServices(t *testing.T) {
	var sawKey, sawUA, sawAPI string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/ss/movies/search":
			sawKey = r.Header.Get("X-API-Key")
			if r.URL.Query().Get("q") != "show name" || r.URL.Query().Get("season") != "2" {
				t.Errorf("subsource search query %v", r.URL.RawQuery)
			}
			w.Write([]byte(`{"data":[{"movieId":77,"title":"Show Name","releaseYear":2020}]}`))
		case r.URL.Path == "/ss/subtitles":
			if r.URL.Query().Get("language") != "arabic" || r.URL.Query().Get("movieId") != "77" || r.URL.Query().Get("episodeNumber") != "10" {
				t.Errorf("subsource list query %v", r.URL.RawQuery)
			}
			w.Write([]byte(`{"data":[{"subtitleId":5,"language":"Arabic","releaseInfo":["Show.Name.S02E10.1080p.WEB-DL"],"hearingImpaired":false},{"subtitleId":6,"language":"Arabic","releaseInfo":["Show.Name.S02E09.720p"]}]}`))
		case r.URL.Path == "/ss/subtitles/5/download":
			w.Write(zipOf(t, map[string]string{"Show.Name.S02E10.srt": "1\n00:00:01,000 --> 00:00:02,000\nمرحبا\n"}))
		case r.URL.Path == "/dl/subtitles":
			if r.URL.Query().Get("api_key") != "dlkey12345" || r.URL.Query().Get("languages") != "AR" {
				t.Errorf("subdl query %v", r.URL.RawQuery)
			}
			w.Write([]byte(`{"status":true,"subtitles":[{"release_name":"Show.Name.S02E10.1080p.WEB-DL.x264","lang":"AR","url":"/subtitle/1-2.zip"},{"release_name":"x","url":"http://evil/x.zip"}]}`))
		case r.URL.Path == "/dl-files/subtitle/1-2.zip":
			w.Write(zipOf(t, map[string]string{"a.srt": "ok-subdl"}))
		case r.URL.Path == "/os/subtitles":
			sawAPI, sawUA = r.Header.Get("Api-Key"), r.Header.Get("User-Agent")
			w.Write([]byte(`{"data":[{"attributes":{"release":"Show.Name.S02E10.WEB","files":[{"file_id":321,"file_name":"x.srt"}]}}]}`))
		case r.URL.Path == "/os/download":
			var b struct{ File_id int64 }
			json.NewDecoder(r.Body).Decode(&b)
			if b.File_id != 321 {
				t.Errorf("file id %d", b.File_id)
			}
			w.Write([]byte(`{"link":"` + "https://example.invalid/x" + `","file_name":"x.srt"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := [4]string{subSourceBase, subDLBase, subDLDownload, openSubBase}
	defer func() { subSourceBase, subDLBase, subDLDownload, openSubBase = old[0], old[1], old[2], old[3] }()
	subSourceBase, subDLBase, subDLDownload, openSubBase = srv.URL+"/ss", srv.URL+"/dl", srv.URL+"/dl-files", srv.URL+"/os"
	keys := subKeys{SubSource: "sskey12345", SubDL: "dlkey12345", OpenSubtitles: "oskey12345"}
	file := "Show.Name.S02E10.1080p.WEB-DL.x264-GRP.mkv"
	c, err := searchSubtitles(context.Background(), keys, file, "ar")
	if err != nil {
		t.Fatal(err)
	}
	if sawKey != "sskey12345" || sawAPI != "oskey12345" || sawUA != subUserAgent {
		t.Fatalf("headers: %q %q %q", sawKey, sawAPI, sawUA)
	}
	services := map[string]int{}
	for _, x := range c {
		services[x.Service]++
	}
	// The wrong episode and the off-site SubDL address are dropped.
	if services["subsource"] != 1 || services["subdl"] != 1 || services["opensubtitles"] != 1 || len(c) != 3 {
		t.Fatalf("candidates %+v", c)
	}
	var ss, dl subCand
	for _, x := range c {
		if x.Service == "subsource" {
			ss = x
		}
		if x.Service == "subdl" {
			dl = x
		}
	}
	name, data, err := downloadSubtitle(context.Background(), keys, ss, file)
	if err != nil || name != "Show.Name.S02E10.srt" || !strings.Contains(string(data), "مرحبا") {
		t.Fatalf("subsource download %q %q %v", name, data, err)
	}
	_, data, err = downloadSubtitle(context.Background(), keys, dl, file)
	if err != nil || string(data) != "ok-subdl" {
		t.Fatalf("subdl download %q %v", data, err)
	}
	// OpenSubtitles only hands out https links; a plain or invalid one is refused.
	if _, _, err := downloadSubtitle(context.Background(), keys, subCand{Service: "opensubtitles", ID: "abc"}, file); err == nil {
		t.Fatal("bad id accepted")
	}
	if _, err := searchSubtitles(context.Background(), subKeys{}, file, "en"); err == nil || !strings.Contains(err.Error(), "key") {
		t.Fatalf("no keys: %v", err)
	}
}

func TestSearchErrorsAreExplained(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "x", 401) }))
	defer srv.Close()
	old := subDLBase
	defer func() { subDLBase = old }()
	subDLBase = srv.URL
	_, err := searchSubtitles(context.Background(), subKeys{SubDL: "dlkey12345"}, "A.Movie.2019.mkv", "en")
	if err == nil || !strings.Contains(err.Error(), "SubDL did not accept the key") {
		t.Fatalf("got %v", err)
	}
}

func TestSubtitleRouteServesAndRejects(t *testing.T) {
	a := testApp(t)
	a.token = strings.Repeat("ab", 24)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dl/subtitles" {
			w.Write([]byte(`{"subtitles":[{"release_name":"A.Movie.2019","url":"/subtitle/9-9.zip"}]}`))
			return
		}
		w.Write(zipOf(t, map[string]string{"m.srt": "hello"}))
	}))
	defer srv.Close()
	oldA, oldB := subDLBase, subDLDownload
	defer func() { subDLBase, subDLDownload = oldA, oldB }()
	subDLBase, subDLDownload = srv.URL+"/dl", srv.URL
	saveSubKeys(a.dir, subKeys{SubDL: "dlkey12345"})
	// The search lists the result and downloads nothing; the route the player picks a row through is what
	// downloads it, and the second request is served from the cache without asking the provider again.
	cands, note := a.subtitleCandidates("0123456789abcdef0123456789abcdef01234567", "A.Movie.2019.1080p.mkv")
	if note != "" || len(cands) != 1 {
		t.Fatalf("search: %d %q", len(cands), note)
	}
	w := httptest.NewRecorder()
	a.torrentSubtitleHTTP(w, httptest.NewRequest("GET", "/x", nil), "subtitle-auto/0123456789abcdef0123456789abcdef01234567/0/sub")
	if w.Code != 200 || w.Body.String() != "hello" {
		t.Fatalf("route %d %q", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	a.torrentSubtitleHTTP(w, httptest.NewRequest("GET", "/x", nil), "subtitle-auto/0123456789abcdef0123456789abcdef01234567/5/sub")
	if w.Code != 404 {
		t.Fatalf("past the end must be 404, got %d", w.Code)
	}
}
