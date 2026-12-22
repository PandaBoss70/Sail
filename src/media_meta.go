package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Metadata for movies and series, pulled from several free providers. Keyless providers (Cinemeta,
// TVmaze, Jikan, AniList) work out of the box; the rest answer once the user saves his own free key
// in Settings. Every field falls back down the provider order when a service is down or does not
// know the title, and ratings are collected from every provider that has one. ThePornDB is an adult
// source: it joins the registry only while mature results are on and its own key is saved.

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
	Adult      bool          `json:"adult,omitempty"`
	Sources    []string      `json:"sources,omitempty"`
}

type metaCandidate struct {
	Source string `json:"source"`
	// Sources lists every provider that offered this same title, after the picker merged them. Source stays the
	// provider whose record the pick uses.
	Sources []string `json:"sources,omitempty"`
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Title   string   `json:"title"`
	Year    string   `json:"year,omitempty"`
	Date    string   `json:"date,omitempty"`
	Poster  string   `json:"poster,omitempty"`
	Adult   bool     `json:"adult,omitempty"`
	score   int
}

// mergeMetaCandidates folds the same title found at several providers into one row, so the picker shows the title
// once with its providers listed under it instead of one row per provider. The first row wins, because it is the
// best ranked, and its own provider is the one the pick fetches the record from.
func mergeMetaCandidates(in []metaCandidate) []metaCandidate {
	out := make([]metaCandidate, 0, len(in))
	at := make(map[string]int, len(in))
	for _, c := range in {
		k := strings.ToLower(strings.TrimSpace(c.Title)) + "|" + strings.TrimSpace(c.Year) + "|" + strings.ToLower(strings.TrimSpace(c.Kind))
		if i, ok := at[k]; ok {
			if len(out[i].Sources) == 0 {
				out[i].Sources = []string{out[i].Source}
			}
			dup := false
			for _, have := range out[i].Sources {
				dup = dup || have == c.Source
			}
			if !dup {
				out[i].Sources = append(out[i].Sources, c.Source)
			}
			continue
		}
		at[k] = len(out)
		out = append(out, c)
	}
	return out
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

// metaEnrichOnly is implemented by providers that can only enrich a matched title (ratings,
// artwork) and cannot search. They are never asked to search and never count as having answered:
// counting their empty success as an answer let a lookup where every real source was unreachable
// report "none of the sources know this title".
type metaEnrichOnly interface{ enrichOnly() bool }

func isEnrichOnly(p metaProvider) bool {
	e, ok := p.(metaEnrichOnly)
	return ok && e.enrichOnly()
}

// metaKeys are the user's own service keys, stored sealed on disk like the subtitle keys.
type metaKeys struct {
	TMDB, MDBList, TVDB, Fanart, OMDb, ThePornDB string
}

var metaServices = []string{"tmdb", "mdblist", "tvdb", "fanart", "omdb", "theporndb"}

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
	case "theporndb":
		return k.ThePornDB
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
	case "theporndb":
		k.ThePornDB = v
	default:
		return false
	}
	return true
}

// metaKeyOK checks the shape of a key before it is saved or checked. ThePornDB hands out tokens that
// carry a separator, so its keys may hold one more character than the other services allow.
func metaKeyOK(service, key string) bool {
	if service == "theporndb" {
		return tpdbKeyPattern.MatchString(key)
	}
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
var metaHTTP = &http.Client{Timeout: 15 * time.Second, Transport: metaTransport()}

// metaTransport keeps its own connection pool, so the sources never queue behind a saturated transfer, and it
// bounds the parts of a request that can stall on their own (name lookup, connect, TLS handshake, first byte).
// A source that stalls on one of them fails inside its own window instead of eating the others' time.
func metaTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	t.TLSHandshakeTimeout = 5 * time.Second
	t.ResponseHeaderTimeout = 10 * time.Second
	t.MaxIdleConnsPerHost = 4
	t.IdleConnTimeout = 60 * time.Second
	return t
}

// metaSearchGrace is how long the search keeps waiting for the other sources once one of them has answered.
// It is far below the per-source window, so the card appears with the sources that answered instead of
// staying empty for the slowest one. When nothing that is this title has arrived by then, the search keeps
// waiting for the rest: the source that has the right title is worth more than a fast wrong card.
const metaSearchGrace = 6 * time.Second

const metaUserAgent = "Sail/" + baseVersion

// metaProviders builds the registry for the keys that are set. Keyless providers are always there;
// a keyed provider without its key is skipped silently. The adult source is left out entirely while
// mature results are off, so it is never asked and its results can never appear.
func metaProviders(keys metaKeys, adult bool) []metaProvider {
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
	if adult && keys.ThePornDB != "" {
		out = append(out, tpdbProvider{key: keys.ThePornDB})
	}
	return out
}

// titleScore rates how well a candidate matches the search, higher is better.
func titleScore(want string, year int, c metaCandidate) int {
	return titleScoreKind(want, year, c, "")
}

// titleScoreKind is titleScore with the kind the file name implies ("series" when it carries an
// episode marker). Prefix and contains matches must land on word boundaries: "Up" used to score
// a good match against "Upstairs" and stop the search waiting for the real film, and an empty
// candidate title scored as a prefix of everything. A same-title candidate of the wrong kind
// (the film when the file is an episode) is penalised below a right-kind prefix match instead
// of tying with it and winning on provider order.
func titleScoreKind(want string, year int, c metaCandidate, wantKind string) int {
	norm := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		for _, r := range []string{":", "-", "'", ".", ",", "!", "?", "  "} {
			s = strings.ReplaceAll(s, r, " ")
		}
		return strings.Join(strings.Fields(s), " ")
	}
	w, g := norm(want), norm(c.Title)
	if w == "" || g == "" {
		return -1
	}
	sc := 0
	switch {
	case g == w:
		sc = 100
	case strings.HasPrefix(g, w+" ") || strings.HasPrefix(w, g+" "):
		sc = 70
	case strings.Contains(" "+g+" ", " "+w+" ") || strings.Contains(" "+w+" ", " "+g+" "):
		sc = 40
	default:
		return -1
	}
	if wantKind != "" && c.Kind != "" && c.Kind != wantKind {
		sc -= 40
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
	Adult     bool          `json:"adult,omitempty"`
	Reason    string        `json:"reason,omitempty"`
	// SceneQuery is the reading of an adult name that resolved it, so the picker opens on the item's own
	// words instead of the cast name the record happens to carry.
	SceneQuery string `json:"sceneQuery,omitempty"`
	// Keys is the set of keyed providers that were configured when this record was fetched
	// (names only, never key values). Adding a provider (say a Fanart key for artwork) makes
	// an older record stale, so the new source gets to enrich it instead of the record being
	// served forever as it was first fetched.
	Keys string `json:"keys,omitempty"`
	// Manual marks a record the user picked by hand. It never expires and a key change never
	// replaces it: an automatic re-lookup must not undo the user's own choice.
	Manual  bool      `json:"manual,omitempty"`
	Updated time.Time `json:"updated"`
}

// metaSuccessTTL is how long a successful lookup is trusted. Providers fix their data and a
// wrong-but-plausible match should not be permanent; after this the title is looked up again.
const metaSuccessTTL = 30 * 24 * time.Hour

// metaKeySet names the keyed providers configured in keys, in registry order.
func metaKeySet(keys metaKeys) string {
	var have []string
	for _, svc := range metaServices {
		if keys.get(svc) != "" {
			have = append(have, svc)
		}
	}
	return strings.Join(have, ",")
}

// metaKeySetNow is metaKeySet for the keys on disk, cached by the keys file's stamp so the
// polling lookup path does not unseal the keys file on every call.
var metaKeySetCache struct {
	sync.Mutex
	dir, stamp, set string
}

func metaKeySetNow(dir string) string {
	stamp := ""
	if st, err := os.Stat(metaKeysFile(dir)); err == nil {
		stamp = fmt.Sprintf("%d-%d", st.ModTime().UnixNano(), st.Size())
	}
	metaKeySetCache.Lock()
	defer metaKeySetCache.Unlock()
	if metaKeySetCache.dir == dir && metaKeySetCache.stamp == stamp && stamp != "" {
		return metaKeySetCache.set
	}
	set := metaKeySet(loadMetaKeys(dir))
	metaKeySetCache.dir, metaKeySetCache.stamp, metaKeySetCache.set = dir, stamp, set
	return set
}

// metaEntryStale reports whether a cached record should be looked up again: a success older
// than metaSuccessTTL, or any record fetched before a provider key that is configured now was
// added. A manual pick is never stale. Removing a key does not stale a record (the data it
// already holds stays valid).
func metaEntryStale(e *metaCacheEntry, keySet string, now time.Time) bool {
	if e == nil || e.Manual {
		return false
	}
	if e.Meta != nil && !e.Updated.IsZero() && now.Sub(e.Updated) > metaSuccessTTL {
		return true
	}
	have := map[string]bool{}
	for _, svc := range strings.Split(e.Keys, ",") {
		if svc != "" {
			have[svc] = true
		}
	}
	for _, svc := range strings.Split(keySet, ",") {
		if svc != "" && !have[svc] {
			return true
		}
	}
	return false
}

func metaCacheDir(stateDir string) string { return filepath.Join(stateDir, "meta-cache") }

// metaFailRetry is how long a failed lookup is trusted before the sources are asked again.
const metaFailRetry = 10 * time.Minute

// metaNoAnswerRetry: when NO source answered (DNS/connect outage), the failure is a network
// moment, not a verdict on the title (live: Reacher auto lookup all-DNS-timeout, manual search
// 15s later found 23 candidates). Such failures are trusted only briefly.
const metaNoAnswerRetry = 45 * time.Second

func metaFailTTL(e *metaCacheEntry) time.Duration {
	if e != nil && e.Reason == "noanswer" {
		return metaNoAnswerRetry
	}
	return metaFailRetry
}

// metaCacheNameOK keeps a request value from ever becoming a path: plain word characters only.
// (The API layer additionally requires a real torrent hash; the cache itself also serves
// longer v2 hashes and internal callers.)
func metaCacheNameOK(hash string) bool {
	if hash == "" || len(hash) > 128 {
		return false
	}
	for _, r := range hash {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func metaCacheRead(stateDir, hash string) *metaCacheEntry {
	if !metaCacheNameOK(hash) {
		return nil // a value from a request never becomes a file name
	}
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
	metaCacheWriteStamp(stateDir, hash, e, time.Now())
}

// metaCacheWriteStamp is metaCacheWrite with an explicit stamp, for keeping a stale record
// whose refresh failed: it is backdated so the refresh is retried after metaFailRetry instead
// of on every poll, without losing the record that was already dressing the card.
func metaCacheWriteStamp(stateDir, hash string, e *metaCacheEntry, stamp time.Time) {
	if !metaCacheNameOK(hash) {
		return // a value from a request never becomes a file name
	}
	e.Updated = stamp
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

// metaCacheClear removes every cached lookup, so a title that was matched wrongly or never matched is looked
// up again from scratch. Only Sail's own per-torrent records in the metadata cache folder are removed.
func (a *App) metaCacheClear() (int, error) {
	a.mu.Lock()
	dir := a.dir
	a.mu.Unlock()
	d := metaCacheDir(dir)
	entries, err := os.ReadDir(d)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	removed := 0
	for _, en := range entries {
		name := en.Name()
		if en.IsDir() || !strings.HasSuffix(name, ".json") || !isTorrentHash(strings.TrimSuffix(name, ".json")) {
			continue
		}
		if os.Remove(filepath.Join(d, name)) == nil {
			removed++
		}
	}
	return removed, nil
}

// metaLookupState keeps one lookup per torrent hash running at a time.
var metaLookupState = struct {
	sync.Mutex
	running map[string]bool
}{running: map[string]bool{}}

var errMetaNoMatch = errors.New("no matching title found")

// metaLookup resolves a torrent's metadata: cached first, otherwise a background search across the
// enabled providers. It never blocks the caller for more than the cache read.
func (a *App) metaLookup(hash, name string, adultOK bool) *metaCacheEntry {
	a.mu.Lock()
	off := a.state.NoMetaLookup
	dir := a.dir
	a.mu.Unlock()
	if off {
		return nil
	}
	// A record looked up while mature results were off never asked the adult source, so it is
	// stale once the setting changes; the same goes for turning the setting back off.
	// A failure is not a verdict for good: a source that was blocked, throttled or slow when the card
	// first looked would otherwise leave this torrent blank for as long as it stays in the list. The
	// manual search always worked because it never reads this record.
	// A success is not a verdict for good either: past its TTL, or once a new provider key is
	// added, it is refreshed in the background while the stale record keeps the card dressed.
	var stale *metaCacheEntry
	if e := metaCacheRead(dir, hash); e != nil && e.Adult == adultOK && (e.Query == "" || e.Query == name) {
		if metaEntryStale(e, metaKeySetNow(dir), time.Now()) {
			if e.Meta != nil {
				stale = e
			}
		} else if e.Meta != nil || (e.Failed && time.Since(e.Updated) < metaFailTTL(e)) {
			return e
		}
	}
	metaLookupState.Lock()
	if metaLookupState.running[hash] {
		metaLookupState.Unlock()
		if stale != nil {
			return stale
		}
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
		e := &metaCacheEntry{Query: name, Adult: adultOK, Keys: metaKeySet(keys)}
		rel := parseReleaseName(name)
		cands, answered, _, unreachable, used := metaFind(ctx, keys, rel, name, adultOK)
		if len(cands) == 0 {
			// The reason tells the card whether nothing answered or nothing matched, so a dead connection is
			// never shown as "no source knows this title". The record is kept for metaFailRetry and then looked
			// up again, so a connection that was down is not a verdict on the title for good.
			e.Failed = true
			e.Reason = metaFailReason(0, answered, nil)
			sailLogC("META", "lookup %q: no match (answered=%d, unreachable=%v, reason=%q)", name, answered, unreachable, e.Reason)
			if stale != nil {
				keep := *stale
				keep.Keys = metaKeySet(keys)
				metaCacheWriteStamp(dir, hash, &keep, time.Now().Add(-metaSuccessTTL+metaFailRetry))
				return
			}
			metaCacheWrite(dir, hash, e)
			return
		}
		e.Candidate = cands[0]
		picked, m, err := metaFetchFirst(ctx, metaProviders(keys, adultOK), cands, adultOK)
		if err == nil {
			e.Candidate = picked
		}
		if err != nil {
			e.Failed = true
			e.Reason = metaFailReason(1, answered, err)
			if stale != nil {
				keep := *stale
				keep.Keys = metaKeySet(keys)
				metaCacheWriteStamp(dir, hash, &keep, time.Now().Add(-metaSuccessTTL+metaFailRetry))
				return
			}
			metaCacheWrite(dir, hash, e)
			return
		}
		if rel.Adult && m.Adult {
			// The card carries the item's own title. A record titled only by its cast is the performer's
			// entry, not the video, and the query the lookup settled on is what the picker starts from.
			m.Title = adultCardTitle(rel, m.Title)
			e.SceneQuery = used
			sailLogC("META", "scene resolved by %q", used)
		}
		e.Meta = m
		metaCacheWrite(dir, hash, e)
		a.metaRefreshPlayer(hash)
	}()
	if stale != nil {
		return stale
	}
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
		actx, cancel := context.WithTimeout(withMetaSource(ctx, p.Name()), d)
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
		var unreach *metaUnreachable
		if attempt >= 2 || (took > 2*time.Second && !errors.As(err, &unreach)) {
			return nil, lastErr
		}
		if errors.As(err, &unreach) {
			// DNS/connect outage: brief pause, then ask again. Live case recovered within ~15s;
			// without this the whole lookup was cached as no-match.
			select {
			case <-ctx.Done():
				return nil, lastErr
			case <-time.After(2 * time.Second):
			}
		}
		if d *= 2; d > 30*time.Second {
			d = 30 * time.Second
		}
	}
	return nil, lastErr
}

// metaSearch asks every search-capable provider and returns the candidates best-first, with how many providers
// were asked, how many answered, and whether every source was unreachable.
func metaSearch(ctx context.Context, providers []metaProvider, raw, title string, year int, adultOK bool) ([]metaCandidate, int, int, bool) {
	var names []string
	for _, p := range providers {
		names = append(names, p.Name())
	}
	key := strings.Join(names, ",") + "|" + strings.ToLower(title) + "|" + strconv.Itoa(year)
	metaSearchCache.Lock()
	if e, ok := metaSearchCache.m[key]; ok && time.Since(e.at) < 20*time.Second {
		metaSearchCache.Unlock()
		return e.cands, e.answered, e.asked, e.unreachable
	}
	metaSearchCache.Unlock()
	cands, answered, asked, unreachable := metaSearchUncached(ctx, providers, raw, title, year, adultOK)
	metaSearchCache.Lock()
	metaSearchCache.m[key] = metaSearchCacheEntry{time.Now(), cands, answered, asked, unreachable}
	metaSearchCache.Unlock()
	return cands, answered, asked, unreachable
}

func metaSearchUncached(ctx context.Context, providers []metaProvider, raw, title string, year int, adultOK bool) ([]metaCandidate, int, int, bool) {
	searchable := providers[:0:0]
	for _, p := range providers {
		if !isEnrichOnly(p) {
			searchable = append(searchable, p)
		}
	}
	providers = searchable
	wantKind := ""
	if parseReleaseName(raw).IsSeries() {
		wantKind = "series"
	}
	var mu sync.Mutex
	var out []metaCandidate
	var wg sync.WaitGroup
	answered := 0
	unreachable := false
	firstAnswer := make(chan struct{}, 1)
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
			if len(cs) > 0 {
				select {
				case firstAnswer <- struct{}{}:
				default:
				}
			}
		}(p)
	}
	// Waiting for every source made the card stay empty for the whole of the slowest one's window. The search
	// stops waiting a short while after the first source answered, so the picker shows the sources that did
	// answer. The remaining goroutines finish on their own and their work is dropped.
	allDone := make(chan struct{})
	go func() { wg.Wait(); close(allDone) }()
	var grace <-chan time.Time
	graceRan := false // the grace ran out once; from here the search waits for every source
waiting:
	for {
		select {
		case <-allDone:
			break waiting
		case <-ctx.Done():
			break waiting
		case <-firstAnswer:
			if grace == nil && !graceRan {
				grace = time.After(metaSearchGrace)
				sailLogC("META", "search for %q: a source answered, the others get %d ms more", title, metaSearchGrace.Milliseconds())
			}
		case <-grace:
			mu.Lock()
			right := metaHaveMatchKind(out, title, year, adultOK, wantKind)
			mu.Unlock()
			if right {
				break waiting
			}
			// Nothing that is this title has arrived yet. A slower source may still have it, and a card that
			// names the wrong film is worse than one that waited: the search waits for the rest of the sources.
			graceRan, grace = true, nil
			sailLogC("META", "search for %q: nothing matched yet when the grace ran out, waiting for the slower sources", title)
		}
	}
	mu.Lock()
	partial := append([]metaCandidate(nil), out...)
	got, wasUnreachable := answered, unreachable
	mu.Unlock()
	var scored []metaCandidate
	seen := map[string]bool{}
	for _, c := range partial {
		if c.Adult && !adultOK {
			continue
		}
		key := c.Source + "|" + c.ID
		if seen[key] {
			continue
		}
		seen[key] = true
		c.score = titleScoreKind(title, year, c, wantKind)
		if c.score < 0 {
			continue
		}
		scored = append(scored, c)
	}
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].score > scored[j].score })
	if len(scored) > 12 {
		scored = scored[:12]
	}
	return scored, got, len(providers), got == 0 && wasUnreachable
}

// metaGoodScore is the score from which a candidate is the title that was asked for: the same title, or a
// title that starts with it or holds it at the start of a word. Below it a candidate only shares words with
// the search, which is not enough to stop waiting for a source that may have the real one.
const metaGoodScore = 70

// metaHaveMatch reports whether one of the candidates is the title that was asked for. It decides whether a
// search stops at the grace or keeps waiting for the slower sources.
func metaHaveMatch(cs []metaCandidate, title string, year int, adultOK bool) bool {
	return metaHaveMatchKind(cs, title, year, adultOK, "")
}

func metaHaveMatchKind(cs []metaCandidate, title string, year int, adultOK bool, wantKind string) bool {
	for _, c := range cs {
		if c.Adult && !adultOK {
			continue
		}
		if titleScoreKind(title, year, c, wantKind) >= metaGoodScore {
			return true
		}
	}
	return false
}

// metaFetch fills the merged record for one picked candidate: full meta from its own provider, then
// every other provider that can enrich it (ratings, artwork, episodes it is missing).
func metaFetch(ctx context.Context, providers []metaProvider, c metaCandidate, adultOK bool) (*mediaMeta, error) {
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
	m := &mediaMeta{Kind: c.Kind, Title: c.Title, Year: c.Year, Poster: c.Poster, Adult: c.Adult}
	if err := src.Meta(withMetaSource(ctx, c.Source), c, m); err != nil {
		return nil, err
	}
	m.Sources = append(m.Sources, c.Source)
	// Enrichment runs one provider at a time, in registry order: the first provider that has a field
	// keeps it, so a re-run gives the same record. Each enricher's deadline is derived from the
	// caller's context, never from the previous enricher's: deriving from a context that was just
	// cancelled left every enricher after the first (ratings, artwork) with a dead context.
	for _, p := range providers {
		if p.Name() == c.Source {
			continue
		}
		ectx, cancel := context.WithTimeout(withMetaSource(ctx, p.Name()), 20*time.Second)
		_ = p.Enrich(ectx, m)
		cancel()
	}
	mergeMeta(m)
	return m, nil
}

// metaFetchFirst fills the record from the best candidate that answers, trying the best three
// distinct candidates before giving up, as the guide promises. One provider being down (or one
// record being gone) must not fail a title eleven other candidates could have filled; the failure
// is cached for metaFailRetry, so a single dead lead used to blank the card for ten minutes.
func metaFetchFirst(ctx context.Context, providers []metaProvider, cands []metaCandidate, adultOK bool) (metaCandidate, *mediaMeta, error) {
	if len(cands) == 0 {
		return metaCandidate{}, nil, errMetaNoMatch
	}
	seen := map[string]bool{}
	var lastErr error
	tried := 0
	for _, c := range cands {
		if tried >= 3 {
			break
		}
		key := c.Source + "|" + c.ID
		if seen[key] {
			continue
		}
		seen[key] = true
		tried++
		m, err := metaFetch(ctx, providers, c, adultOK)
		if err == nil {
			if tried > 1 {
				sailLogC("META", "candidate %s/%s filled the record after %d tries", c.Source, c.ID, tried)
			}
			return c, m, nil
		}
		lastErr = err
		sailLogC("META", "candidate %s/%s could not fill the record: %v", c.Source, c.ID, err)
		if ctx.Err() != nil {
			break
		}
	}
	return cands[0], nil, lastErr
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
	// The hover card labels the file with episodeMarker, so the metadata is looked up with that same reading:
	// two parsers that disagree about a name is how one card came to show episode 5's file beside episode 2's
	// title and label. A name with no season in it ("Show.E05.mkv") matches on the episode number alone.
	if season, ep, ok := episodeMarker(fileName); ok {
		for i := range m.Episodes {
			if m.Episodes[i].Season == season && m.Episodes[i].Episode == ep {
				return &m.Episodes[i]
			}
		}
		if !reSeasonEpisode.MatchString(fileName) {
			for i := range m.Episodes {
				if m.Episodes[i].Episode == ep {
					return &m.Episodes[i]
				}
			}
		}
	}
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

// metaLeadSources are the providers a candidate may come from: the ones that can lead a match.
// Ratings/artwork-only providers are absent, as is anything the client invents.
var metaLeadSources = map[string]bool{
	"cinemeta": true, "tvmaze": true, "myanimelist": true, "anilist": true,
	"tmdb": true, "tvdb": true, "omdb": true,
	"theporndb": true, "extra": true, // the adult source, under either name it ships with
}

// validMetaCandidate checks a candidate that arrived from the page before its source, kind or id is
// used to build a provider address or its poster is stored. The id itself may hold the separators
// providers use; every provider escapes it as one address segment when it asks.
func validMetaCandidate(c metaCandidate) bool {
	if !metaLeadSources[c.Source] {
		return false
	}
	if c.Kind != "movie" && c.Kind != "series" {
		return false
	}
	if id := strings.TrimSpace(c.ID); id == "" || len(id) > 256 || strings.ContainsAny(id, " \t\r\n\x00") {
		return false
	}
	if len(c.Title) > 500 || len(c.Year) > 16 || len(c.Date) > 32 {
		return false
	}
	for _, s := range c.Sources {
		if !metaLeadSources[s] {
			return false
		}
	}
	if c.Poster != "" {
		u, err := url.Parse(c.Poster)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return false
		}
	}
	return true
}

// metaLookupOff reports whether metadata lookup is turned off. The manual search and pick honour it
// too: off means nothing is looked up, not only that the automatic card stays away.
func (a *App) metaLookupOff() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state.NoMetaLookup
}

// metaPick replaces the cached match for a torrent with a candidate the user chose by hand.
func (a *App) metaPick(hash, name string, c metaCandidate, adultOK bool) (*mediaMeta, error) {
	if a.metaLookupOff() {
		return nil, errors.New("metadata lookup is turned off in Settings")
	}
	if !isTorrentHash(hash) || !validMetaCandidate(c) || (c.Adult && !adultOK) {
		return nil, errors.New("invalid metadata candidate")
	}
	a.mu.Lock()
	dir := a.dir
	a.mu.Unlock()
	keys := loadMetaKeys(a.dir)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	m, err := metaFetch(ctx, metaProviders(keys, adultOK), c, adultOK)
	if err != nil {
		return nil, err
	}
	metaCacheWrite(dir, hash, &metaCacheEntry{Query: name, Candidate: c, Meta: m, Adult: adultOK, Keys: metaKeySet(keys), Manual: true})
	return m, nil
}

// metaEpisodeFields reads the cached metadata for a torrent and maps one of its video file names to
// the episode it is, for the player's hover cards. Empty strings when nothing is resolved yet. The label is
// the episode the metadata itself describes, so a caller can tell whether it belongs to the file it asked
// about.
func (a *App) metaEpisodeFields(hash, fileName string) (title, plot, label string) {
	a.mu.Lock()
	off := a.state.NoMetaLookup
	dir := a.dir
	a.mu.Unlock()
	if off {
		return "", "", ""
	}
	e := metaCacheRead(dir, hash)
	if e == nil || e.Meta == nil {
		return "", "", ""
	}
	ep := e.Meta.episodeFor(fileName)
	if ep == nil {
		return "", "", ""
	}
	return ep.Name, ep.Overview, fmt.Sprintf("S%02dE%02d", ep.Season, ep.Episode)
}

// cardMeta is the metadata one hover card may show. The card describes one episode and the file is what it
// describes, so metadata that turns out to be a different episode than the file's own marker is dropped
// instead of being drawn beside that file's name: a card that says two episode numbers at once is worse than
// one with no title at all.
func (a *App) cardMeta(hash, name, ep string) (title, plot string) {
	title, plot, label := a.metaEpisodeFields(hash, name)
	if label != "" && ep != "" && label != ep {
		return "", ""
	}
	return title, plot
}

// metaAdultOK reports whether searches may include adult-tagged results. It is the single gate every
// lookup uses: the switch must be on AND carry this install's signature, so a hand-edited or copied
// settings file leaves the extra source off.
func (a *App) metaAdultOK() bool {
	a.mu.Lock()
	on, sig, dir := a.state.MetaAdult, a.state.MetaAdultSig, a.dir
	a.mu.Unlock()
	if !on || sig == "" {
		return false
	}
	return adultSigValid(dir, sig)
}

// metaFind resolves a release name to the candidates it could be and returns the query that produced
// them. An adult name is asked of the adult source first, with the name's own words and a check that the
// answer really is this video; an ordinary release goes to the ordinary sources exactly as before.
func metaFind(ctx context.Context, keys metaKeys, rel releaseName, raw string, adultOK bool) ([]metaCandidate, int, int, bool, string) {
	if sceneLookupApplies(rel) {
		// Route by type: an adult-shaped name is asked ONLY of the adult source, never sent to
		// ordinary providers; an ordinary title is never sent to the adult source (below).
		if !adultOK || keys.ThePornDB == "" {
			return nil, 0, 0, false, rel.Title
		}
		return metaFindScene(ctx, keys, rel, raw)
	}
	cands, answered, asked, unreachable := metaSearch(ctx, metaProviders(keys, false), raw, rel.Title, rel.Year, adultOK)
	return cands, answered, asked, unreachable, rel.Title
}

// sceneLookupApplies reports whether a name is one the scene source should be asked about: a site with a
// release date and a cast, or a site written in front of the title. An ordinary film that merely carries
// an "xxx" in its name is not, and neither is a short name with nothing to identify it.
func sceneLookupApplies(rel releaseName) bool {
	return rel.Adult && (rel.Scene || rel.SitePrefix)
}

// metaFindScene asks the adult source with the readings of a scene name, most specific first, and keeps
// the first reading that answers with a scene the name can actually be.
// sceneSource builds the adult source. It is a variable so a test can stand in for the service and the
// whole resolution path is exercised without the network.
var sceneSource = func(key string) metaProvider { return tpdbProvider{key: key} }

func metaFindScene(ctx context.Context, keys metaKeys, rel releaseName, raw string) ([]metaCandidate, int, int, bool, string) {
	prov := []metaProvider{sceneSource(keys.ThePornDB)}
	answered, asked, unreachable := 0, 0, false
	for _, q := range sceneQueries(rel, raw) {
		cs, a, n, u := metaSearchRaw(ctx, prov, q, q)
		answered += a
		asked += n
		unreachable = unreachable || u
		if a == 0 {
			continue
		}
		if picked, ok := scenePick(rel, cs); ok {
			sailLogC("META", "scene query: %d of %d candidate(s) are this video", len(picked), len(cs))
			return picked, answered, asked, unreachable, q
		}
		sailLogC("META", "scene query: none of %d candidate(s) is this video", len(cs))
	}
	return nil, answered, asked, unreachable, rel.AdultName()
}

// metaSearchRaw asks the given sources once and returns their candidates as they came, without the title
// containment test. A scene's own title is the site's words, not the search string, so scoring by title
// containment throws away every correct answer and keeps the performer entry instead.
func metaSearchRaw(ctx context.Context, providers []metaProvider, raw, title string) ([]metaCandidate, int, int, bool) {
	var out []metaCandidate
	answered, asked, unreachable := 0, 0, false
	for _, p := range providers {
		if isEnrichOnly(p) {
			continue
		}
		asked++
		cs, err := metaSearchOne(ctx, p, raw, title, 0)
		if err != nil {
			var u *metaUnreachable
			if errors.As(err, &u) {
				unreachable = true
			}
			continue
		}
		answered++
		out = append(out, cs...)
	}
	return out, answered, asked, unreachable
}

// scenePick keeps the candidates a scene name can actually be, best first, and returns nothing when no
// candidate can be told apart from the site's other scenes. A name with a release date keeps only scenes
// released that day; a name without one must share the site and some of its own words. Provider order
// never decides.
func scenePick(rel releaseName, cs []metaCandidate) ([]metaCandidate, bool) {
	type scored struct {
		c metaCandidate
		s int
	}
	var best []scored
	for _, c := range cs {
		if s := sceneScore(rel, c); s > 0 {
			best = append(best, scored{c, s})
		}
	}
	if len(best) == 0 {
		return nil, false
	}
	sort.SliceStable(best, func(i, j int) bool { return best[i].s > best[j].s })
	var out []metaCandidate
	for _, b := range best {
		if b.s == best[0].s {
			out = append(out, b.c)
		}
	}
	return out, len(out) > 0
}

// sceneScore rates one candidate against the name. A matching release date decides it; the site and the
// name's own words support it; a scene released on another day is never this video.
func sceneScore(rel releaseName, c metaCandidate) int {
	words := " " + normWords(c.Title) + " "
	sc := 0
	dated := rel.Date != "" && c.Date != ""
	if dated {
		if !sameSceneDate(rel.Date, c.Date) {
			return -1
		}
		sc += 100
	}
	if site := normWords(strings.ReplaceAll(rel.Site, ".", " ")); site != "" && strings.Contains(words, " "+site+" ") {
		sc += 30
	}
	hits := 0
	for _, w := range strings.Fields(rel.Rest) {
		if len([]rune(w)) < 3 {
			continue
		}
		if strings.Contains(words, " "+strings.ToLower(w)+" ") {
			hits++
		}
	}
	if hits > 3 {
		hits = 3
	}
	sc += 10 * hits
	if dated {
		return sc
	}
	if sc >= 40 {
		return sc
	}
	return -1
}

// sameSceneDate compares a name's YY.MM.DD release date with a source's YYYY-MM-DD date.
func sameSceneDate(relDate, candDate string) bool {
	p := strings.Split(relDate, ".")
	if len(p) != 3 {
		return false
	}
	y, _ := strconv.Atoi(p[0])
	m, _ := strconv.Atoi(p[1])
	d, _ := strconv.Atoi(p[2])
	if y < 100 {
		y += 2000
	}
	want := fmt.Sprintf("%04d-%02d-%02d", y, m, d)
	got := strings.TrimSpace(candDate)
	if len(got) >= 10 {
		got = got[:10]
	}
	return got == want
}

// normWords lowercases a title and turns its punctuation into single spaces, so a word test is a word
// test and not a substring accident.
func normWords(s string) string {
	s = strings.ToLower(s)
	s = strings.NewReplacer(":", " ", "-", " ", "'", " ", ".", " ", ",", " ", "_", " ", "/", " ", "(", " ", ")", " ", "[", " ", "]", " ").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

// adultCardTitle is the title the card shows for an adult scene: the record's own title when it names the
// film, otherwise the item's own name, so the card never reads as a different video.
func adultCardTitle(rel releaseName, record string) string {
	words := " " + normWords(record) + " "
	if site := normWords(strings.ReplaceAll(rel.Site, ".", " ")); site != "" && strings.Contains(words, " "+site+" ") {
		return record
	}
	// A short record whose words all come out of the name's own cast is the performer's entry, not the
	// video: the card shows the item's name instead. A record that brings words of its own is the film.
	rec := strings.Fields(normWords(record))
	if len(rec) > 0 && len(rec) <= 3 && wordsInside(rec, rel.Rest) {
		if n := rel.AdultName(); n != "" {
			return n
		}
	}
	if len(rec) >= 2 {
		return record
	}
	if n := rel.AdultName(); n != "" {
		return n
	}
	return record
}

// wordsInside reports whether every word of a record title appears in the name's own words.
func wordsInside(rec []string, rest string) bool {
	have := map[string]bool{}
	for _, w := range strings.Fields(normWords(rest)) {
		have[w] = true
	}
	for _, w := range rec {
		if !have[w] {
			return false
		}
	}
	return true
}

// sceneQueries are the readings of an adult name the source is asked with, most specific first: the
// name's own words with the technical tokens gone (site, date, film and cast as the site wrote them),
// then the site with its release date, then the site alone. A bare cast name is never asked on its own,
// because that is what resolves to another video of the same performer.
func sceneQueries(rel releaseName, raw string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
		if s == "" || seen[strings.ToLower(s)] {
			return
		}
		seen[strings.ToLower(s)] = true
		out = append(out, s)
	}
	// Title alone first: live case "[Site] Performer - Sneaky Mom 2 (05.05.2018) rq" returned
	// 0 as performer+title+rq and 8 as the bare title. Then title+site, title+performer, full name.
	if rel.SceneTitle != "" {
		add(rel.SceneTitle)
		if rel.Site != "" {
			add(rel.SceneTitle + " " + strings.Join(strings.Fields(strings.ReplaceAll(rel.Site, ".", " ")), " "))
		}
		if rel.Performers != "" {
			add(rel.SceneTitle + " " + rel.Performers)
		}
	}
	add(cleanAdultQuery(rel.AdultName()))
	site := strings.Join(strings.Fields(strings.ReplaceAll(rel.Site, ".", " ")), " ")
	if site != "" {
		if rel.Date != "" {
			add(site + " " + rel.Date)
		}
		add(site)
	} else if rel.Rest != "" {
		add(rel.Rest)
	}
	if len(out) == 0 {
		add(rel.Title)
		add(raw)
	}
	return out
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

// cleanAdultQuery strips quality shorthand (rq/hq/lq/mq) that providers do not know.
func cleanAdultQuery(s string) string {
	var out []string
	for _, w := range strings.Fields(s) {
		switch strings.ToLower(w) {
		case "rq", "hq", "lq", "mq":
			continue
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

// Recent identical searches are deduped: the picker re-asked the same query several times in
// seconds (live log), each time hitting every provider. Cache 20s, keyed by title/year/providers.
type metaSearchCacheEntry struct {
	at          time.Time
	cands       []metaCandidate
	answered    int
	asked       int
	unreachable bool
}

var metaSearchCache = struct {
	sync.Mutex
	m map[string]metaSearchCacheEntry
}{m: map[string]metaSearchCacheEntry{}}
