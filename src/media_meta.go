package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Metadata for movies and series, pulled from several free providers. Keyless providers (Cinemeta,
// TVmaze, Jikan, AniList) work out of the box; the rest answer once the user saves his own free key
// in Settings. Every field falls back down the provider order when a service is down or does not
// know the title, and ratings are collected from every provider that has one.

type metaRating struct {
	Source string `json:"source"`
	Score  string `json:"score"`
}

type metaEpisode struct {
	Season    int    `json:"season"`
	Episode   int    `json:"episode"`
	Name      string `json:"name"`
	Overview  string `json:"overview,omitempty"`
	Thumbnail string `json:"thumbnail,omitempty"`
	Rating    string `json:"rating,omitempty"`
}

// mediaMeta is the merged result for one title. Kind is "movie" or "series" (anime is a series with
// an anime source). Image fields hold provider URLs; the page loads them through the meta-img route.
type mediaMeta struct {
	Title      string        `json:"title"`
	Year       string        `json:"year,omitempty"`
	Kind       string        `json:"kind"`
	Plot       string        `json:"plot,omitempty"`
	Poster     string        `json:"poster,omitempty"`
	Background string        `json:"background,omitempty"`
	Logo       string        `json:"logo,omitempty"`
	Ratings    []metaRating  `json:"ratings,omitempty"`
	Episodes   []metaEpisode `json:"episodes,omitempty"`
	IMDbID     string        `json:"imdb,omitempty"`
	TVDBID     string        `json:"tvdb,omitempty"`
	Sources    []string      `json:"sources,omitempty"`
}

type metaCandidate struct {
	Source string `json:"source"`
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Year   string `json:"year,omitempty"`
	Poster string `json:"poster,omitempty"`
	// Mature marks a candidate the providers tag as adult. It is never sent to the window: such a
	// candidate is dropped in metaSearch, so it can never appear in a list or be picked.
	Mature bool `json:"-"`
	score  int
}

// metaProvider is one metadata service. Search finds candidates; Meta fills the merged record for a
// picked candidate; Enrich adds what the service knows about an already-matched title (ratings,
// artwork) and may leave everything untouched when it has nothing.
type metaProvider interface {
	Name() string
	NeedsKey() bool
	Search(ctx context.Context, title string, year int) ([]metaCandidate, error)
	Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error
	Enrich(ctx context.Context, m *mediaMeta) error
}

// metaKeys are the user's own service keys, stored sealed on disk like the subtitle keys.
type metaKeys struct {
	TMDB, MDBList, TVDB, Fanart, OMDb string
}

var metaServices = []string{"tmdb", "mdblist", "tvdb", "fanart", "omdb"}

func metaKeysFile(dir string) string { return filepath.Join(dir, "meta-keys.dat") }

func loadMetaKeys(dir string) metaKeys {
	var k metaKeys
	b, err := os.ReadFile(metaKeysFile(dir))
	if err != nil {
		return k
	}
	if p, err := unprotectLocal(b); err == nil {
		_ = json.Unmarshal(p, &k)
	}
	return k
}

func saveMetaKeys(dir string, k metaKeys) error {
	b, err := json.Marshal(k)
	if err != nil {
		return err
	}
	p, err := protectLocal(b)
	if err != nil {
		return err
	}
	tmp := metaKeysFile(dir) + ".tmp"
	if err := os.WriteFile(tmp, p, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, metaKeysFile(dir))
}

func (k metaKeys) get(service string) string {
	switch service {
	case "tmdb":
		return k.TMDB
	case "mdblist":
		return k.MDBList
	case "tvdb":
		return k.TVDB
	case "fanart":
		return k.Fanart
	case "omdb":
		return k.OMDb
	}
	return ""
}

func (k *metaKeys) set(service, v string) bool {
	switch service {
	case "tmdb":
		k.TMDB = v
	case "mdblist":
		k.MDBList = v
	case "tvdb":
		k.TVDB = v
	case "fanart":
		k.Fanart = v
	case "omdb":
		k.OMDb = v
	default:
		return false
	}
	return true
}

// metaKeyOK checks the shape of a key before it is saved or checked.
func metaKeyOK(service, key string) bool {
	return subKeyPattern.MatchString(key)
}

func validMetaService(s string) bool {
	for _, x := range metaServices {
		if x == s {
			return true
		}
	}
	return false
}

// metaHTTP is the one client every metadata call shares; each call also carries its own timeout.
var metaHTTP = &http.Client{Timeout: 15 * time.Second}

const metaUserAgent = "Sail/" + baseVersion

// metaProviders builds the registry for the keys that are set. Keyless providers are always there;
// a keyed provider without its key is skipped silently.
func metaProviders(keys metaKeys) []metaProvider {
	out := []metaProvider{
		cinemetaProvider{},
		tvmazeProvider{},
		jikanProvider{},
		anilistProvider{},
	}
	if keys.TMDB != "" {
		out = append(out, tmdbProvider{key: keys.TMDB})
	}
	if keys.MDBList != "" {
		out = append(out, mdblistProvider{key: keys.MDBList})
	}
	if keys.TVDB != "" {
		out = append(out, &tvdbProvider{key: keys.TVDB})
	}
	if keys.Fanart != "" {
		out = append(out, fanartProvider{key: keys.Fanart})
	}
	if keys.OMDb != "" {
		out = append(out, omdbProvider{key: keys.OMDb})
	}
	return out
}

// titleScore rates how well a candidate matches the search, higher is better.
func titleScore(want string, year int, c metaCandidate) int {
	norm := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		for _, r := range []string{":", "-", "'", ".", ",", "!", "?", "  "} {
			s = strings.ReplaceAll(s, r, " ")
		}
		return strings.Join(strings.Fields(s), " ")
	}
	w, g := norm(want), norm(c.Title)
	sc := 0
	switch {
	case g == w:
		sc = 100
	case strings.HasPrefix(g, w) || strings.HasPrefix(w, g):
		sc = 70
	case strings.Contains(g, w) || strings.Contains(w, g):
		sc = 40
	default:
		return -1
	}
	if year > 0 && c.Year != "" {
		if strings.HasPrefix(c.Year, itoa(year)) {
			sc += 30
		} else {
			sc -= 20
		}
	}
	return sc
}

// metaCacheEntry is one torrent's resolved metadata on disk.
type metaCacheEntry struct {
	Query     string        `json:"query"`
	Candidate metaCandidate `json:"candidate"`
	Meta      *mediaMeta    `json:"meta,omitempty"`
	Pending   bool          `json:"pending,omitempty"`
	Failed    bool          `json:"failed,omitempty"`
	Reason    string        `json:"reason,omitempty"`
	Updated   time.Time     `json:"updated"`
}

func metaCacheDir(stateDir string) string { return filepath.Join(stateDir, "meta-cache") }

func metaCacheRead(stateDir, hash string) *metaCacheEntry {
	b, err := os.ReadFile(filepath.Join(metaCacheDir(stateDir), hash+".json"))
	if err != nil {
		return nil
	}
	var e metaCacheEntry
	if json.Unmarshal(b, &e) != nil {
		return nil
	}
	return &e
}

func metaCacheWrite(stateDir, hash string, e *metaCacheEntry) {
	e.Updated = time.Now()
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	dir := metaCacheDir(stateDir)
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	tmp := filepath.Join(dir, hash+".tmp")
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, filepath.Join(dir, hash+".json"))
	}
}

// metaLookupState keeps one lookup per torrent hash running at a time.
var metaLookupState = struct {
	sync.Mutex
	running map[string]bool
}{running: map[string]bool{}}

var errMetaNoMatch = errors.New("no matching title found")

// metaLookup resolves a torrent's metadata: cached first, otherwise a background search across the
// enabled providers. It never blocks the caller for more than the cache read.
func (a *App) metaLookup(hash, name string) *metaCacheEntry {
	a.mu.Lock()
	off := a.state.NoMetaLookup
	dir := a.dir
	a.mu.Unlock()
	if off {
		return nil
	}
	if e := metaCacheRead(dir, hash); e != nil && (e.Meta != nil || e.Failed) {
		return e
	}
	metaLookupState.Lock()
	if metaLookupState.running[hash] {
		metaLookupState.Unlock()
		return &metaCacheEntry{Pending: true}
	}
	metaLookupState.running[hash] = true
	metaLookupState.Unlock()
	keys := loadMetaKeys(a.dir)
	go func() {
		defer func() {
			metaLookupState.Lock()
			delete(metaLookupState.running, hash)
			metaLookupState.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		e := &metaCacheEntry{Query: name}
		rel := parseReleaseName(name)
		cands, answered, _, unreachable := metaFind(ctx, keys, rel, name)
		if len(cands) == 0 {
			if answered == 0 {
				// Nothing answered at all. A slow or dropped connection is not a verdict on the title, so
				// nothing is cached and the next look asks again instead of showing a dead card.
				sailLogC("META", "lookup %q: no source answered (unreachable=%v), nothing cached", name, unreachable)
				return
			}
			e.Failed = true
			metaCacheWrite(dir, hash, e)
			return
		}
		e.Candidate = cands[0]
		m, err := metaFetch(ctx, metaProviders(keys), cands[0])
		if err != nil {
			e.Failed = true
			metaCacheWrite(dir, hash, e)
			return
		}
		e.Meta = m
		metaCacheWrite(dir, hash, e)
		a.metaRefreshPlayer(hash)
	}()
	return &metaCacheEntry{Pending: true}
}

// metaSearch asks every search-capable provider and returns the candidates best-first, with how many
// providers were asked and how many of them answered. Every failure is written to the log, so a silent
// service or a blocked network leaves a trace instead of an empty window.
// metaProviderDeadline is how long one source may take for one search. MyAnimeList answers slowly on a busy
// connection, so it gets a wider window than the rest instead of being dropped early.
func metaProviderDeadline(name string) time.Duration {
	if name == "myanimelist" {
		return 10 * time.Second
	}
	return 8 * time.Second
}

// metaSearchOne asks one provider, and asks once more with a wider window when the first attempt fails, so one
// slow or dropped reply does not take that source out of the lookup.
func metaSearchOne(ctx context.Context, p metaProvider, raw, title string, year int) ([]metaCandidate, error) {
	d := metaProviderDeadline(p.Name())
	var lastErr error
	for attempt := 1; attempt <= 2; attempt++ {
		started := time.Now()
		actx, cancel := context.WithTimeout(ctx, d)
		var cs []metaCandidate
		var err error
		if np, ok := p.(metaNameProvider); ok && raw != "" {
			cs, err = np.SearchName(actx, raw, title, year)
		} else {
			cs, err = p.Search(actx, title, year)
		}
		cancel()
		if err == nil {
			if attempt > 1 {
				sailLogC("META", "search %s for %q answered on retry after %d ms", p.Name(), title, time.Since(started).Milliseconds())
			}
			return cs, nil
		}
		lastErr = err
		took := time.Since(started)
		sailLogC("META", "search %s for %q attempt %d failed after %d ms: %v", p.Name(), title, attempt, took.Milliseconds(), err)
		if ctx.Err() != nil {
			return nil, lastErr
		}
		// Ask again only when the first attempt failed quickly, which is what a dropped connection or a
		// momentary server error looks like. A source that used its whole window did not answer, and asking
		// it again only makes the card wait twice as long for the same silence.
		if attempt >= 2 || took > 2*time.Second {
			return nil, lastErr
		}
		if d *= 2; d > 30*time.Second {
			d = 30 * time.Second
		}
	}
	return nil, lastErr
}

// metaSearch asks every search-capable provider and returns the candidates best-first, with how many providers
// were asked, how many answered, and whether every source was unreachable.
func metaSearch(ctx context.Context, providers []metaProvider, raw, title string, year int) ([]metaCandidate, int, int, bool) {
	var mu sync.Mutex
	var out []metaCandidate
	var wg sync.WaitGroup
	answered := 0
	unreachable := false
	for _, p := range providers {
		wg.Add(1)
		go func(p metaProvider) {
			defer wg.Done()
			cs, err := metaSearchOne(ctx, p, raw, title, year)
			if err != nil {
				var u *metaUnreachable
				if errors.As(err, &u) {
					mu.Lock()
					unreachable = true
					mu.Unlock()
				}
				return
			}
			sailLogC("META", "search %s for %q answered %d candidate(s)", p.Name(), title, len(cs))
			mu.Lock()
			out = append(out, cs...)
			answered++
			mu.Unlock()
		}(p)
	}
	wg.Wait()
	var scored []metaCandidate
	seen := map[string]bool{}
	for _, c := range out {
		if c.Mature {
			continue
		}
		key := c.Source + "|" + c.ID
		if seen[key] {
			continue
		}
		seen[key] = true
		c.score = titleScore(title, year, c)
		if c.score < 0 {
			continue
		}
		scored = append(scored, c)
	}
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].score > scored[j].score })
	if len(scored) > 12 {
		scored = scored[:12]
	}
	return scored, answered, len(providers), answered == 0 && unreachable
}

// metaFetch fills the merged record for one picked candidate: full meta from its own provider, then
// every other provider that can enrich it (ratings, artwork, episodes it is missing).
func metaFetch(ctx context.Context, providers []metaProvider, c metaCandidate) (*mediaMeta, error) {
	var src metaProvider
	for _, p := range providers {
		if p.Name() == c.Source {
			src = p
			break
		}
	}
	if src == nil {
		return nil, errMetaNoMatch
	}
	m := &mediaMeta{Kind: c.Kind, Title: c.Title, Year: c.Year, Poster: c.Poster}
	if err := src.Meta(ctx, c, m); err != nil {
		return nil, err
	}
	m.Sources = append(m.Sources, c.Source)
	// Enrichment runs one provider at a time, in registry order: the first provider that has a field
	// keeps it, so a re-run gives the same record.
	for _, p := range providers {
		if p.Name() == c.Source {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		_ = p.Enrich(ctx, m)
		cancel()
	}
	mergeMeta(m)
	return m, nil
}

// mergeMeta applies the per-field best-choice rule after every provider had its say: ratings are
// unioned and sorted, empty fields stay empty rather than wrong.
func mergeMeta(m *mediaMeta) {
	seen := map[string]bool{}
	var rs []metaRating
	for _, r := range m.Ratings {
		k := strings.ToLower(r.Source)
		if seen[k] || r.Score == "" {
			continue
		}
		seen[k] = true
		rs = append(rs, r)
	}
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].Source < rs[j].Source })
	m.Ratings = rs
	sort.SliceStable(m.Episodes, func(i, j int) bool {
		if m.Episodes[i].Season != m.Episodes[j].Season {
			return m.Episodes[i].Season < m.Episodes[j].Season
		}
		return m.Episodes[i].Episode < m.Episodes[j].Episode
	})
}

// episodeFor maps a video file name to its episode in the merged record, by SxxEyy in the name.
func (m *mediaMeta) episodeFor(fileName string) *metaEpisode {
	r := parseReleaseName(fileName)
	if r.Season == 0 && r.Episode == 0 {
		return nil
	}
	for i := range m.Episodes {
		if m.Episodes[i].Season == r.Season && m.Episodes[i].Episode == r.Episode {
			return &m.Episodes[i]
		}
	}
	return nil
}

// metaPick replaces the cached match for a torrent with a candidate the user chose by hand.
func (a *App) metaPick(hash, name string, c metaCandidate) (*mediaMeta, error) {
	a.mu.Lock()
	dir := a.dir
	a.mu.Unlock()
	keys := loadMetaKeys(a.dir)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	m, err := metaFetch(ctx, metaProviders(keys), c)
	if err != nil {
		return nil, err
	}
	metaCacheWrite(dir, hash, &metaCacheEntry{Query: name, Candidate: c, Meta: m})
	return m, nil
}

// metaEpisodeFields reads the cached metadata for a torrent and maps one of its video file names to
// the episode it is, for the player's hover cards. Empty strings when nothing is resolved yet.
func (a *App) metaEpisodeFields(hash, fileName string) (title, plot string) {
	a.mu.Lock()
	off := a.state.NoMetaLookup
	dir := a.dir
	a.mu.Unlock()
	if off {
		return "", ""
	}
	e := metaCacheRead(dir, hash)
	if e == nil || e.Meta == nil {
		return "", ""
	}
	ep := e.Meta.episodeFor(fileName)
	if ep == nil {
		return "", ""
	}
	return ep.Name, ep.Overview
}

// metaFind searches the enabled providers and returns the candidates best-first, with how many were
// asked, how many answered, and whether every source was unreachable.
func metaFind(ctx context.Context, keys metaKeys, rel releaseName, raw string) ([]metaCandidate, int, int, bool) {
	return metaSearch(ctx, metaProviders(keys), raw, rel.Title, rel.Year)
}

// metaNameProvider is implemented by providers that can search the raw release name as well as the
// parsed title, which finds scene releases a plain title search misses.
type metaNameProvider interface {
	SearchName(ctx context.Context, raw, title string, year int) ([]metaCandidate, error)
}

// metaRefreshPlayer re-sends the player's next/previous card data once metadata for the playing torrent
// has resolved, so the hover cards fill in without waiting for the next file.
func (a *App) metaRefreshPlayer(hash string) {
	e := a.torrentEngine()
	e.mu.Lock()
	st := e.streams[hash]
	e.mu.Unlock()
	if st == nil {
		return
	}
	a.refreshPnJSON(hash, st.File)
}
