package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakeProvider answers from canned data; it records whether it was asked.
type fakeProvider struct {
	name      string
	needsKey  bool
	cands     []metaCandidate
	searchErr error
	meta      func(c metaCandidate, m *mediaMeta) error
	enrich    func(m *mediaMeta) error
	delay     time.Duration
	asked     bool
}

func (f *fakeProvider) Name() string   { return f.name }
func (f *fakeProvider) NeedsKey() bool { return f.needsKey }
func (f *fakeProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	f.asked = true
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return f.cands, f.searchErr
}
func (f *fakeProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error {
	if f.meta != nil {
		return f.meta(c, m)
	}
	return nil
}
func (f *fakeProvider) Enrich(ctx context.Context, m *mediaMeta) error {
	if f.enrich != nil {
		return f.enrich(m)
	}
	return nil
}

func TestMetaSearchScoresAndFilters(t *testing.T) {
	p := &fakeProvider{name: "fake", cands: []metaCandidate{
		{Source: "fake", ID: "1", Kind: "movie", Title: "Dune", Year: "1984"},
		{Source: "fake", ID: "2", Kind: "movie", Title: "Dune", Year: "2021"},
		{Source: "fake", ID: "3", Kind: "movie", Title: "Adult Dune Parody", Year: "2021", Adult: true},
		{Source: "fake", ID: "4", Kind: "movie", Title: "Completely Different"},
	}}
	down := &fakeProvider{name: "down", searchErr: errors.New("service down")}
	got, _, _, _ := metaSearch(context.Background(), []metaProvider{down, p}, "", "Dune", 2021, false)
	if len(got) == 0 || got[0].ID != "2" {
		t.Fatalf("best match must be the 2021 Dune, got %+v", got)
	}
	for _, c := range got {
		if c.Adult {
			t.Fatal("adult candidate must be filtered when adultOK is false")
		}
		if c.ID == "4" {
			t.Fatal("unrelated title must not score")
		}
	}
	got, _, _, _ = metaSearch(context.Background(), []metaProvider{p}, "", "Dune", 2021, true)
	found := false
	for _, c := range got {
		if c.ID == "3" {
			found = true
		}
	}
	if !found {
		t.Fatal("adult candidate must be listed when the hidden switch is on")
	}
}

func TestMetaFetchMergeAndFallback(t *testing.T) {
	lead := &fakeProvider{name: "lead", meta: func(c metaCandidate, m *mediaMeta) error {
		m.Plot = "the plot"
		m.Poster = "poster"
		m.IMDbID = "tt999"
		m.addRating("IMDb", "8.5")
		return nil
	}}
	broken := &fakeProvider{name: "broken", enrich: func(m *mediaMeta) error { return errors.New("down") }}
	fanartish := &fakeProvider{name: "art", enrich: func(m *mediaMeta) error {
		m.Logo = "logo"
		m.Background = "bg"
		m.addSource("art")
		return nil
	}}
	ratings := &fakeProvider{name: "rat", enrich: func(m *mediaMeta) error {
		m.addRating("Rotten Tomatoes", "91")
		m.addRating("IMDb", "8.5") // duplicate: must not appear twice
		return nil
	}}
	m, err := metaFetch(context.Background(), []metaProvider{lead, broken, fanartish, ratings}, metaCandidate{Source: "lead", ID: "x", Kind: "movie", Title: "T"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if m.Plot != "the plot" || m.Logo != "logo" || m.Background != "bg" {
		t.Fatalf("merge: %+v", m)
	}
	if len(m.Ratings) != 2 {
		t.Fatalf("ratings must be deduped: %+v", m.Ratings)
	}
	if len(m.Episodes) != 0 {
		t.Fatal("a movie has no episodes")
	}
}

func TestEpisodeFor(t *testing.T) {
	m := &mediaMeta{Episodes: []metaEpisode{
		{Season: 1, Episode: 2, Name: "The second"},
		{Season: 3, Episode: 1, Name: "Third season opener"},
	}}
	ep := m.episodeFor("Show.Name.S03E01.1080p.WEB-DL.mkv")
	if ep == nil || ep.Name != "Third season opener" {
		t.Fatalf("episodeFor: %+v", ep)
	}
	if m.episodeFor("Show.Name.S01E01.1080p.mkv") != nil {
		t.Fatal("unknown episode must return nil")
	}
	if m.episodeFor("Movie.2021.1080p.mkv") != nil {
		t.Fatal("a movie file has no episode")
	}
}

// TestCinemetaParsing runs the real Cinemeta provider against a local server.
func TestCinemetaParsing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog/movie/top/search=dune.json":
			json.NewEncoder(w).Encode(map[string]any{"metas": []map[string]any{
				{"id": "tt15239678", "type": "movie", "name": "Dune: Part Two", "poster": "https://images.metahub.space/poster/small/tt15239678/img", "releaseInfo": "2024"},
			}})
		case "/meta/movie/tt15239678.json":
			json.NewEncoder(w).Encode(map[string]any{"meta": map[string]any{
				"id": "tt15239678", "name": "Dune: Part Two", "year": "2024", "description": "Paul unites.",
				"poster": "p", "background": "b", "logo": "l", "imdbRating": "8.5",
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := cinemetaBase
	cinemetaBase = srv.URL
	defer func() { cinemetaBase = old }()
	p := cinemetaProvider{}
	cs, err := p.Search(context.Background(), "dune", 2024)
	if err != nil || len(cs) != 1 || cs[0].ID != "tt15239678" {
		t.Fatalf("search: %+v %v", cs, err)
	}
	m := &mediaMeta{Kind: "movie"}
	if err := p.Meta(context.Background(), cs[0], m); err != nil {
		t.Fatal(err)
	}
	if m.Plot != "Paul unites." || m.Logo != "l" || m.IMDbID != "tt15239678" {
		t.Fatalf("meta: %+v", m)
	}
	if len(m.Ratings) != 1 || m.Ratings[0].Source != "IMDb" || m.Ratings[0].Score != "8.5" {
		t.Fatalf("rating: %+v", m.Ratings)
	}
}

func TestMetaKeysRoundTrip(t *testing.T) {
	dir := t.TempDir()
	k := metaKeys{}
	if !k.set("tmdb", "abc") || !k.set("omdb", "def") || k.set("nope", "x") {
		t.Fatal("set")
	}
	if err := saveMetaKeys(dir, k); err != nil {
		t.Fatal(err)
	}
	back := loadMetaKeys(dir)
	if back.TMDB != "abc" || back.OMDb != "def" || back.TVDB != "" {
		t.Fatalf("round trip: %+v", back)
	}
}

// One source that never answers used to hold the card empty for its whole window. The search now returns
// what did answer, shortly after the first answer, so the picker is not left blank.
func TestMetaSearchShowsWhatAnsweredWithoutWaitingForASlowSource(t *testing.T) {
	fast := &fakeProvider{name: "fast", cands: []metaCandidate{{Source: "fast", ID: "1", Kind: "movie", Title: "Dune", Year: "2021"}}}
	slow := &fakeProvider{name: "slow", delay: 30 * time.Second, cands: []metaCandidate{{Source: "slow", ID: "9", Kind: "movie", Title: "Dune", Year: "2021"}}}
	started := time.Now()
	got, answered, asked, unreachable := metaSearch(context.Background(), []metaProvider{slow, fast}, "", "Dune", 2021, false)
	if took := time.Since(started); took > metaSearchGrace+3*time.Second {
		t.Fatalf("the search waited %v for a source that never answers", took)
	}
	if answered != 1 || asked != 2 || unreachable {
		t.Fatalf("answered %d of %d, unreachable %v", answered, asked, unreachable)
	}
	if len(got) != 1 || got[0].Source != "fast" {
		t.Fatalf("the card must show the source that answered, got %+v", got)
	}
}

// A source slower than the grace still decides the card when nothing that is this title has arrived yet:
// the search keeps waiting for it instead of stopping on a candidate that only shares a word.
func TestMetaSearchWaitsForASlowSourceWhenNothingMatchedYet(t *testing.T) {
	near := &fakeProvider{name: "near", cands: []metaCandidate{{Source: "near", ID: "1", Kind: "movie", Title: "The Reacher Chronicles"}}}
	right := &fakeProvider{name: "right", delay: metaSearchGrace + 700*time.Millisecond,
		cands: []metaCandidate{{Source: "right", ID: "2", Kind: "series", Title: "Reacher", Year: "2022"}}}
	got, answered, asked, _ := metaSearch(context.Background(), []metaProvider{near, right}, "", "Reacher", 0, false)
	if answered != 2 || asked != 2 {
		t.Fatalf("answered %d of %d, want both", answered, asked)
	}
	if len(got) == 0 || got[0].Source != "right" {
		t.Fatalf("the slow source that has the title must win, got %+v", got)
	}
}

// metaHaveMatch is what decides between stopping at the grace and waiting: only a candidate that is the
// title (or starts with it) counts, a word-sharing candidate does not.
func TestMetaHaveMatchNeedsTheTitle(t *testing.T) {
	near := []metaCandidate{{Source: "s", Title: "The Reacher Chronicles"}}
	if metaHaveMatch(near, "Reacher", 0, false) {
		t.Fatal("a candidate that only shares a word must not stop the wait")
	}
	if !metaHaveMatch([]metaCandidate{{Source: "s", Title: "Reacher"}}, "Reacher", 0, false) {
		t.Fatal("the title itself must stop the wait")
	}
}
