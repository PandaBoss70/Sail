package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ctxProvider records the context each call arrived with, so a test can see whether the context was
// already cancelled and whether it carried the source name the request log needs.
type ctxProvider struct {
	name      string
	searchCtx context.Context
	metaCtx   context.Context
	enrichCtx context.Context
	onEnrich  func(ctx context.Context, m *mediaMeta) error
}

func (p *ctxProvider) Name() string   { return p.name }
func (p *ctxProvider) NeedsKey() bool { return false }
func (p *ctxProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	p.searchCtx = ctx
	return []metaCandidate{{Source: p.name, ID: "1", Kind: "movie", Title: title}}, nil
}
func (p *ctxProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error {
	p.metaCtx = ctx
	m.Plot = "plot"
	return nil
}
func (p *ctxProvider) Enrich(ctx context.Context, m *mediaMeta) error {
	p.enrichCtx = ctx
	if p.onEnrich != nil {
		return p.onEnrich(ctx, m)
	}
	return nil
}

func ctxSource(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	s, _ := ctx.Value(metaSourceKey{}).(string)
	return s
}

// B1: the enrich loop derived each provider's context from the previous provider's cancelled one, so
// every enricher after the first (MDBList ratings, Fanart artwork) got a dead context and could never
// add anything. B3: each call must also carry its source name, or the per-request log line never prints.
func TestMetaEnrichContextsStayAliveAndCarrySource(t *testing.T) {
	lead := &ctxProvider{name: "lead"}
	first := &ctxProvider{name: "first"}
	second := &ctxProvider{name: "second", onEnrich: func(ctx context.Context, m *mediaMeta) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		m.Logo = "logo"
		return nil
	}}
	m, err := metaFetch(context.Background(), []metaProvider{lead, first, second},
		metaCandidate{Source: "lead", ID: "1", Kind: "movie", Title: "T"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if m.Logo != "logo" {
		t.Fatalf("the second enricher never ran with a live context: %+v", m)
	}
	if got := ctxSource(lead.metaCtx); got != "lead" {
		t.Fatalf("Meta context source %q, want lead (request logging is dead without it)", got)
	}
	if got := ctxSource(first.enrichCtx); got != "first" {
		t.Fatalf("first Enrich context source %q, want first", got)
	}
	if got := ctxSource(second.enrichCtx); got != "second" {
		t.Fatalf("second Enrich context source %q, want second", got)
	}
}

// B3: a search asks each provider with a context naming that provider.
func TestMetaSearchContextCarriesSource(t *testing.T) {
	p := &ctxProvider{name: "searcher"}
	if _, _, _, _ = metaSearch(context.Background(), []metaProvider{p}, "", "Dune", 2021, false); ctxSource(p.searchCtx) != "searcher" {
		t.Fatalf("Search context source %q, want searcher", ctxSource(p.searchCtx))
	}
}

// B3: a key check is a metadata request too: it must leave the per-request log line, with the key
// itself never in the line.
func TestMetaKeyCheckLogsRequestWithoutKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()
	old := tmdbBase
	tmdbBase = srv.URL
	defer func() { tmdbBase = old }()
	logDir := t.TempDir()
	setAppLogDir(logDir)
	defer setAppLogDir("")
	if got := checkMetaKey(context.Background(), "tmdb", "SECRETKEY12345"); got != keyValid {
		t.Fatalf("key check %q, want valid", got)
	}
	log := readAppLog(logDir)
	if !strings.Contains(log, "tmdb GET") || !strings.Contains(log, "/search/movie") {
		t.Fatalf("no per-request log line for the key check:\n%s", log)
	}
	if strings.Contains(log, "SECRETKEY12345") {
		t.Fatalf("the key itself reached the log:\n%s", log)
	}
}

var errTestDown = errors.New("down")

// B2: TMDB search stores a series candidate as "series:<id>", but TMDB's own endpoint is /tv/<id>.
// Meta built /series/<id> (always 404) and the episode fetch was gated on kind "tv", which the
// candidate never carries, so TMDB could never lead a series.
func TestTMDBSeriesMetaUsesTVEndpointAndFetchesEpisodes(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/tv/123":
			w.Write([]byte(`{"name":"Reacher","first_air_date":"2022-02-04","overview":"plot","vote_average":8.1,"seasons":[{"season_number":0},{"season_number":1}],"external_ids":{"imdb_id":"tt9289966","tvdb_id":393164}}`))
		case "/tv/123/season/1":
			w.Write([]byte(`{"episodes":[{"season_number":1,"episode_number":1,"name":"Welcome","overview":"o","vote_average":7.9}]}`))
		case "/movie/55":
			w.Write([]byte(`{"title":"Dune","release_date":"2021-10-22","imdb_id":"tt1160419"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := tmdbBase
	tmdbBase = srv.URL
	defer func() { tmdbBase = old }()
	p := tmdbProvider{key: "k"}
	m := &mediaMeta{Kind: "series", Title: "Reacher"}
	if err := p.Meta(context.Background(), metaCandidate{Source: "tmdb", ID: "series:123", Kind: "series", Title: "Reacher"}, m); err != nil {
		t.Fatalf("series meta: %v (paths %v)", err, paths)
	}
	if len(m.Episodes) != 1 || m.Episodes[0].Name != "Welcome" || m.IMDbID != "tt9289966" {
		t.Fatalf("series record: %+v", m)
	}
	m2 := &mediaMeta{Kind: "movie", Title: "Dune"}
	if err := p.Meta(context.Background(), metaCandidate{Source: "tmdb", ID: "movie:55", Kind: "movie", Title: "Dune"}, m2); err != nil {
		t.Fatalf("movie meta: %v (paths %v)", err, paths)
	}
	want := "/tv/123,/tv/123/season/1,/movie/55"
	if strings.Join(paths, ",") != want {
		t.Fatalf("paths %v, want %s", paths, want)
	}
	// A kind TMDB does not have is refused instead of interpolated into the address.
	if err := p.Meta(context.Background(), metaCandidate{Source: "tmdb", ID: "person:9", Kind: "series"}, &mediaMeta{}); err == nil {
		t.Fatal("an unknown TMDB kind must be refused")
	}
}

// B4: when the best candidate's provider cannot fill the record, the lookup tries the next
// candidates (best three, distinct) instead of failing the whole title for ten minutes.
func TestMetaFetchFirstFallsBackToNextCandidates(t *testing.T) {
	bad := &fakeProvider{name: "bad", meta: func(c metaCandidate, m *mediaMeta) error { return errTestDown }}
	good := &fakeProvider{name: "good", meta: func(c metaCandidate, m *mediaMeta) error { m.Plot = "from good"; return nil }}
	never := &fakeProvider{name: "never", meta: func(c metaCandidate, m *mediaMeta) error { m.Plot = "never"; return nil }}
	cands := []metaCandidate{
		{Source: "bad", ID: "1", Kind: "series", Title: "Reacher"},
		{Source: "bad", ID: "1", Kind: "series", Title: "Reacher"}, // same record again: not a second try
		{Source: "good", ID: "2", Kind: "series", Title: "Reacher"},
		{Source: "never", ID: "3", Kind: "series", Title: "Reacher"},
	}
	picked, m, err := metaFetchFirst(context.Background(), []metaProvider{bad, good, never}, cands, false)
	if err != nil || m == nil || m.Plot != "from good" || picked.Source != "good" {
		t.Fatalf("fallback: picked %+v meta %+v err %v", picked, m, err)
	}
	// Only the best three distinct candidates are tried.
	fourth := &fakeProvider{name: "fourth", meta: func(c metaCandidate, m *mediaMeta) error { m.Plot = "fourth"; return nil }}
	cands = []metaCandidate{
		{Source: "bad", ID: "1", Kind: "movie", Title: "T"},
		{Source: "bad", ID: "2", Kind: "movie", Title: "T"},
		{Source: "bad", ID: "3", Kind: "movie", Title: "T"},
		{Source: "fourth", ID: "4", Kind: "movie", Title: "T"},
	}
	if _, _, err := metaFetchFirst(context.Background(), []metaProvider{bad, fourth}, cands, false); err == nil {
		t.Fatal("the fourth candidate must not be tried; the guide promises the best three")
	}
	if _, _, err := metaFetchFirst(context.Background(), []metaProvider{bad}, nil, false); err == nil {
		t.Fatal("no candidates is an error, not an empty record")
	}
}

// B7: MDBList and Fanart cannot search; their Search returned an empty success, so they counted as
// "answered" and a lookup where every real source was unreachable could still report "none of the
// sources know this title". Enrich-only providers are not asked and do not count.
func TestMetaSearchDoesNotCountEnrichOnlyProvidersAsAnswered(t *testing.T) {
	dead := &fakeProvider{name: "dead", searchErr: &metaUnreachable{errors.New("no such host")}}
	providers := []metaProvider{mdblistProvider{key: "k"}, fanartProvider{key: "k"}, dead}
	cands, answered, asked, unreachable := metaSearch(context.Background(), providers, "", "Reacher", 2022, false)
	if len(cands) != 0 || answered != 0 || asked != 1 || !unreachable {
		t.Fatalf("cands %v answered %d asked %d unreachable %v, want 0/0/1/true", cands, answered, asked, unreachable)
	}
	if reason := metaFailReason(0, answered, nil); reason != "noanswer" {
		t.Fatalf("reason %q, want noanswer", reason)
	}
	// The raw (scene) search counts the same way.
	if _, a, n, _ := metaSearchRaw(context.Background(), providers, "x", "x"); a != 0 || n != 1 {
		t.Fatalf("raw answered %d asked %d, want 0/1", a, n)
	}
}

// B7: OMDb answers HTTP 200 with Response:"False" for a bad key or a used-up limit. That was parsed
// as an empty success, so a wrong key looked like "no such title". "Movie not found!" really is an
// empty answer and stays one.
func TestOMDbErrorFieldIsNotAnEmptySuccess(t *testing.T) {
	mode := "badkey"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "badkey":
			w.Write([]byte(`{"Response":"False","Error":"Invalid API key!"}`))
		case "limit":
			w.Write([]byte(`{"Response":"False","Error":"Request limit reached!"}`))
		case "notfound":
			w.Write([]byte(`{"Response":"False","Error":"Movie not found!"}`))
		default:
			w.Write([]byte(`{"Search":[{"Title":"Dune","Year":"2021","imdbID":"tt1160419","Type":"movie","Poster":"N/A"}],"Response":"True"}`))
		}
	}))
	defer srv.Close()
	old := omdbBase
	omdbBase = srv.URL + "/?"
	defer func() { omdbBase = old }()
	p := omdbProvider{key: "k"}
	for _, m := range []string{"badkey", "limit"} {
		mode = m
		if _, err := p.Search(context.Background(), "Dune", 2021); err == nil {
			t.Fatalf("OMDb %s must be an error, not an empty answer", m)
		}
		if err := p.Meta(context.Background(), metaCandidate{Source: "omdb", ID: "tt1160419", Kind: "movie"}, &mediaMeta{}); err == nil {
			t.Fatalf("OMDb Meta %s must be an error", m)
		}
	}
	mode = "notfound"
	if cs, err := p.Search(context.Background(), "Nope", 0); err != nil || len(cs) != 0 {
		t.Fatalf("not found is an honest empty answer: %v %v", cs, err)
	}
	mode = "ok"
	if cs, err := p.Search(context.Background(), "Dune", 2021); err != nil || len(cs) != 1 {
		t.Fatalf("good answer: %v %v", cs, err)
	}
}

// B7: SubDL answers HTTP 200 with status:false for a wrong key; the search parsed that as "no
// results" (only the key check looked at status). It is an error now, so the panel can say so.
func TestSubDLErrorFieldIsNotNoResults(t *testing.T) {
	mode := "badkey"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "badkey":
			w.Write([]byte(`{"status":false,"error":"Invalid API key"}`))
		case "none":
			w.Write([]byte(`{"status":true,"subtitles":[]}`))
		default: // no status field at all: older shape, still readable
			w.Write([]byte(`{"subtitles":[{"release_name":"A.Movie.2019.1080p","lang":"EN","url":"/subtitle/x.zip"}]}`))
		}
	}))
	defer srv.Close()
	old := subDLBase
	subDLBase = srv.URL
	defer func() { subDLBase = old }()
	q := parseSubQuery("A.Movie.2019.1080p.mkv")
	if _, err := searchSubDL(context.Background(), "badkey123", q, findSubLang("en"), "A.Movie.2019.1080p.mkv"); err == nil {
		t.Fatal("SubDL status:false must be an error, not no results")
	}
	mode = "none"
	if cs, err := searchSubDL(context.Background(), "k", q, findSubLang("en"), "A.Movie.2019.1080p.mkv"); err != nil || len(cs) != 0 {
		t.Fatalf("honest empty: %v %v", cs, err)
	}
	mode = "legacy"
	if cs, err := searchSubDL(context.Background(), "k", q, findSubLang("en"), "A.Movie.2019.1080p.mkv"); err != nil || len(cs) != 1 {
		t.Fatalf("answer without a status field: %v %v", cs, err)
	}
}

// Baseline flake: Jikan Search hardcoded the real API address, ignoring jikanBase, so tests that
// point every provider at a local server still asked the live service (slow, network-dependent,
// and able to answer for real). It uses the base like every other provider now.
func TestJikanSearchUsesItsBase(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Write([]byte(`{"data":[{"mal_id":1,"title":"Cowboy Bebop","type":"TV","year":1998,"rating":"R","images":{"jpg":{"large_image_url":"p"}}}]}`))
	}))
	defer srv.Close()
	old := jikanBase
	jikanBase = srv.URL
	defer func() { jikanBase = old }()
	cs, err := jikanProvider{}.Search(context.Background(), "Cowboy Bebop", 1998)
	if err != nil || len(cs) != 1 || cs[0].Source != "myanimelist" || path != "/anime" {
		t.Fatalf("jikan search: %+v %v path %q", cs, err, path)
	}
}

// B9: two different uploads can carry the same release name. Identity and the cache key ignored the
// provider's id, so they deduped to one row and a cached file could be served for the other upload.
func TestSubCandIdentityAndCacheKeyIncludeCandidateID(t *testing.T) {
	a := subCand{Service: "subdl", Lang: "ar", Name: "Movie.2019.1080p.WEB-DL-GRP", ID: "/subtitle/one.zip"}
	b := subCand{Service: "subdl", Lang: "ar", Name: "Movie.2019.1080p.WEB-DL-GRP", ID: "/subtitle/two.zip"}
	if subCandIdentity(a) == subCandIdentity(b) {
		t.Fatal("same name, different provider id must be two subtitles")
	}
	if subCandKey(a) == subCandKey(b) {
		t.Fatal("same name, different provider id must not share a cache file")
	}
	if subCandIdentity(a) != subCandIdentity(a) || subCandKey(a) != subCandKey(a) {
		t.Fatal("the same candidate must keep one identity and cache key")
	}
	if got := dedupeSubCands([]subCand{a, b, a}); len(got) != 2 {
		t.Fatalf("dedupe kept %d rows, want both uploads once: %+v", len(got), got)
	}
}

// B5: a subtitle session belonged to the hash, not the file. Moving to the next episode (or a
// search that found nothing, errored, or was off) left the previous episode's candidates in the
// session, and the panel/U key offered them for the new file.
func TestSubtitleSessionResetsOnFileChangeNoneErrorAndOff(t *testing.T) {
	a := testApp(t)
	saveSubKeys(a.dir, subKeys{SubDL: "dlkey12345"})
	hash := "6123456789abcdef0123456789abcdef01234567"
	old := searchSubtitles
	defer func() { searchSubtitles = old }()
	seed := func() {
		setSubSession(hash, &subSession{File: "Show.S01E01.mkv", Lang: "en",
			Cands: []subCand{{Service: "subdl", Lang: "en", Name: "Show.S01E01.en", ID: "/subtitle/old.zip"}}})
	}
	assertCleared := func(what string) {
		t.Helper()
		ss := getSubSession(hash)
		if ss == nil || ss.File != "Show.S01E02.mkv" || len(ss.Cands) != 0 {
			t.Fatalf("%s: session still holds the old episode: %+v", what, ss)
		}
	}
	// New file, search finds nothing.
	seed()
	searchSubtitles = func(ctx context.Context, keys subKeys, file, lang string) ([]subCand, error) { return nil, nil }
	if _, note := a.subtitleCandidates(hash, "Show.S01E02.mkv"); note != "none" {
		t.Fatalf("note %q, want none", note)
	}
	assertCleared("none")
	// New file, search errors.
	seed()
	searchSubtitles = func(ctx context.Context, keys subKeys, file, lang string) ([]subCand, error) {
		return nil, errTestDown
	}
	if _, note := a.subtitleCandidates(hash, "Show.S01E02.mkv"); note != "error" {
		t.Fatalf("note %q, want error", note)
	}
	assertCleared("error")
	// New file, auto search off: no search runs, and the old rows still go.
	seed()
	a.mu.Lock()
	a.state.TorrentCfg.NoSubAuto = true
	a.mu.Unlock()
	if c, note := a.subtitleCandidates(hash, "Show.S01E02.mkv"); c != nil || note != "" {
		t.Fatalf("off: %v %q", c, note)
	}
	assertCleared("off")
	a.mu.Lock()
	a.state.TorrentCfg.NoSubAuto = false
	a.mu.Unlock()
	// Same file, a later search finds nothing: the earlier rows are cleared, not re-offered.
	setSubSession(hash, &subSession{File: "Show.S01E02.mkv", Lang: "en",
		Cands: []subCand{{Service: "subdl", Lang: "en", Name: "Show.S01E02.en", ID: "/subtitle/x.zip"}}})
	searchSubtitles = func(ctx context.Context, keys subKeys, file, lang string) ([]subCand, error) { return nil, nil }
	if _, note := a.subtitleCandidates(hash, "Show.S01E02.mkv"); note != "none" {
		t.Fatalf("note %q, want none", note)
	}
	assertCleared("same-file none")
	// A successful search for the new file replaces the session with its own rows.
	seed()
	searchSubtitles = func(ctx context.Context, keys subKeys, file, lang string) ([]subCand, error) {
		return []subCand{{Service: "subdl", Lang: lang, Name: "Show.S01E02." + lang, ID: "/subtitle/new.zip"}}, nil
	}
	cands, note := a.subtitleCandidates(hash, "Show.S01E02.mkv")
	if note != "" || len(cands) != 1 {
		t.Fatalf("success: %v %q", cands, note)
	}
	if ss := getSubSession(hash); ss == nil || ss.File != "Show.S01E02.mkv" || len(ss.Cands) != 1 || ss.Cands[0].ID != "/subtitle/new.zip" {
		t.Fatalf("session after success: %+v", ss)
	}
}

// B11: manual meta-search/meta-pick ignored the off switch (docs: nothing is looked up then), the
// hash flowed unvalidated into cache file paths, and a client-supplied candidate's source/kind/id
// were interpolated into provider addresses. All three are validated now.
func TestMetaSearchAndPickHonourOffSwitchAndValidateInput(t *testing.T) {
	a := testApp(t)
	hash := "0123456789abcdef0123456789abcdef01234567"
	call := func(body string) (int, string) {
		w := httptest.NewRecorder()
		a.torrentRoute(w, httptest.NewRequest("POST", "/api/torrents", strings.NewReader(body)))
		return w.Code, w.Body.String()
	}
	a.mu.Lock()
	a.state.NoMetaLookup = true
	a.mu.Unlock()
	if code, _ := call(`{"Action":"meta-search","Query":"Dune","Hash":"` + hash + `"}`); code != 403 {
		t.Fatalf("meta-search with lookup off: %d, want 403 (nothing may be looked up)", code)
	}
	if code, _ := call(`{"Action":"meta-pick","Hash":"` + hash + `","Name":"Dune","Candidate":{"source":"cinemeta","id":"tt1160419","kind":"movie","title":"Dune"}}`); code != 403 {
		t.Fatalf("meta-pick with lookup off: %d, want 403", code)
	}
	a.mu.Lock()
	a.state.NoMetaLookup = false
	a.mu.Unlock()
	for name, body := range map[string]string{
		"traversal hash pick":   `{"Action":"meta-pick","Hash":"../../evil","Name":"x","Candidate":{"source":"cinemeta","id":"tt1","kind":"movie","title":"x"}}`,
		"traversal hash search": `{"Action":"meta-search","Query":"Dune","Hash":"../../evil"}`,
		"unknown source":        `{"Action":"meta-pick","Hash":"` + hash + `","Name":"x","Candidate":{"source":"evil","id":"1","kind":"movie","title":"x"}}`,
		"enrich-only source":    `{"Action":"meta-pick","Hash":"` + hash + `","Name":"x","Candidate":{"source":"fanart","id":"1","kind":"movie","title":"x"}}`,
		"bad kind":              `{"Action":"meta-pick","Hash":"` + hash + `","Name":"x","Candidate":{"source":"cinemeta","id":"tt1","kind":"../../x","title":"x"}}`,
		"empty id":              `{"Action":"meta-pick","Hash":"` + hash + `","Name":"x","Candidate":{"source":"cinemeta","id":"","kind":"movie","title":"x"}}`,
		"poster scheme":         `{"Action":"meta-pick","Hash":"` + hash + `","Name":"x","Candidate":{"source":"cinemeta","id":"tt1","kind":"movie","title":"x","poster":"file:///etc/passwd"}}`,
		"adult while gate off":  `{"Action":"meta-pick","Hash":"` + hash + `","Name":"x","Candidate":{"source":"cinemeta","id":"tt1","kind":"movie","title":"x","adult":true}}`,
	} {
		if code, body := call(body); code != 400 {
			t.Fatalf("%s: %d %q, want 400", name, code, body)
		}
	}
	if e := metaCacheRead(a.dir, hash); e != nil {
		t.Fatalf("a refused pick wrote a cache record: %+v", e)
	}
	// The cache itself refuses a non-hash name, whatever the caller.
	metaCacheWrite(a.dir, "../../evil", &metaCacheEntry{Query: "x"})
	if metaCacheRead(a.dir, "../../evil") != nil {
		t.Fatal("cache read/write must refuse a value that is not a torrent hash")
	}
}

// B11: a candidate id is one address segment, escaped, never extra path pieces.
func TestMetaProviderIDsArePathEscaped(t *testing.T) {
	var escaped string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		escaped = r.URL.EscapedPath()
		w.Write([]byte(`{"meta":{"id":"tt1","name":"Dune","year":"2021"}}`))
	}))
	defer srv.Close()
	old := cinemetaBase
	cinemetaBase = srv.URL
	defer func() { cinemetaBase = old }()
	m := &mediaMeta{Kind: "movie"}
	err := cinemetaProvider{}.Meta(context.Background(),
		metaCandidate{Source: "cinemeta", ID: "tt1/../../evil?x=1", Kind: "movie", Title: "Dune"}, m)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(escaped, "/evil") || !strings.Contains(escaped, "%2F") {
		t.Fatalf("candidate id escaped into extra path pieces: %q", escaped)
	}
	if err := (cinemetaProvider{}).Meta(context.Background(),
		metaCandidate{Source: "cinemeta", ID: "tt1", Kind: "../series", Title: "x"}, &mediaMeta{}); err == nil {
		t.Fatal("a kind that is not movie/series must be refused")
	}
}

// B18: the U key's position belongs to the file on screen; it resets when a file loads instead of
// carrying the previous episode's position into this one's results.
func TestPlayerSubPositionResetsOnFileLoaded(t *testing.T) {
	if !strings.Contains(mpvLuaScript, `mp.register_event("file-loaded", function() subk = tonumber(opts.subk) or 0 end)`) {
		t.Fatal("subk must reset on file-loaded")
	}
}

// B19: a used-up limit is not a wrong key, and a 200 with a garbage body is not proof a key works.
func TestMetaKeyCheckLimitAndGarbageAreNotVerdicts(t *testing.T) {
	mode := "limit"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "limit":
			w.Write([]byte(`{"Response":"False","Error":"Request limit reached!"}`))
		case "badkey":
			w.Write([]byte(`{"Response":"False","Error":"Invalid API key!"}`))
		case "garbage":
			w.Write([]byte(`<html>blocked</html>`))
		default:
			w.Write([]byte(`{"results":[]}`))
		}
	}))
	defer srv.Close()
	oldO, oldT, oldF := omdbBase, tmdbBase, fanartBase
	omdbBase, tmdbBase, fanartBase = srv.URL+"/?", srv.URL, srv.URL
	defer func() { omdbBase, tmdbBase, fanartBase = oldO, oldT, oldF }()
	if got := checkMetaKey(context.Background(), "omdb", "somekey123"); got != keyUnreachable {
		t.Fatalf("OMDb limit: %q, want unreachable (a limit is not a wrong key)", got)
	}
	mode = "badkey"
	if got := checkMetaKey(context.Background(), "omdb", "somekey123"); got != keyInvalid {
		t.Fatalf("OMDb bad key: %q, want invalid", got)
	}
	mode = "garbage"
	for _, svc := range []string{"tmdb", "fanart"} {
		if got := checkMetaKey(context.Background(), svc, "somekey123"); got != keyUnreachable {
			t.Fatalf("%s garbage 200: %q, want unreachable", svc, got)
		}
	}
	mode = "ok"
	if got := checkMetaKey(context.Background(), "tmdb", "somekey123"); got != keyValid {
		t.Fatalf("tmdb good answer: %q, want valid", got)
	}
}

// Automatic lookup must not keep showing a cached "no match" that the manual
// Search title path contradicts: a failure recorded under an earlier/poorer
// torrent name is re-looked-up once the real name is known.
func TestMetaLookupIgnoresFailureCachedUnderDifferentName(t *testing.T) {
	a := testApp(t)
	hash := "0123456789abcdef0123456789abcdef01234567"
	metaCacheWrite(a.dir, hash, &metaCacheEntry{Query: "magnet", Failed: true, Reason: "nomatch"})
	if e := metaCacheRead(a.dir, hash); e == nil || !e.Failed {
		t.Fatal("setup: failure should be cached")
	}
	// Same name: cached failure is served (no provider storm).
	if e := a.metaLookup(hash, "magnet", false); e == nil || !e.Failed {
		t.Fatal("same-name failure should be served from cache")
	}
	// Real name arrived: the stale failure must not answer for it.
	if e := a.metaLookup(hash, "Some Movie 2024 1080p", false); e == nil || e.Failed {
		t.Fatal("failure cached under a different name must trigger a fresh lookup")
	}
}
