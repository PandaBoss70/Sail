package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The metadata providers. Keyless: Cinemeta (Stremio's data), TVmaze, Jikan (MyAnimeList), AniList.
// Keyed by the user's own free key: TMDB, MDBList, TVDB, Fanart.tv, OMDb.

// metaSourceKey carries the name of the source making a request, so every request that source makes is
// logged with its exact address, its answer and how long it took.
type metaSourceKey struct{}

// withMetaSource names the source for the requests made with this context.
func withMetaSource(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, metaSourceKey{}, name)
}

// metaAddress splits an address into what is logged: the address itself and its parameters in the order
// they were sent. API keys and tokens are blanked, everything else is kept exactly as requested, because a
// wrong or mangled address or parameter is the whole point of the line. The parameters are logged as their
// own field because the log masks the ?query part of any address it sees, which would hide the search word.
func metaAddress(raw string) (base, params string) {
	u, err := url.Parse(raw)
	if err != nil {
		return raw, ""
	}
	trimmed := *u
	trimmed.RawQuery = ""
	trimmed.Fragment = ""
	base = trimmed.String()
	var parts []string
	for _, kv := range strings.Split(u.RawQuery, "&") {
		if kv == "" {
			continue
		}
		k, v, _ := strings.Cut(kv, "=")
		switch strings.ToLower(k) {
		case "api_key", "apikey", "api-key", "key", "token", "access_token", "bearer":
			v = "redacted"
		}
		parts = append(parts, k+"="+v)
	}
	return base, strings.Join(parts, "&")
}

// metaRequestLine writes one line per request: the source, the method, the exact address, its parameters,
// the answer and the time. note carries parameters that travel in a request body rather than the address.
func metaRequestLine(ctx context.Context, method, u, note string, started time.Time, code, size int, err error) {
	source, _ := ctx.Value(metaSourceKey{}).(string)
	if source == "" {
		return
	}
	ms := time.Since(started).Milliseconds()
	base, params := metaAddress(u)
	if note != "" {
		if params != "" {
			params += "&" + note
		} else {
			params = note
		}
	}
	if params != "" {
		base += " params=" + params
	}
	switch {
	case err != nil && code == 0:
		sailLogC("META", "%s %s %s failed after %d ms: %v", source, method, base, ms, err)
	case err != nil:
		sailLogC("META", "%s %s %s -> %d after %d ms, %d bytes: %v", source, method, base, code, ms, size, err)
	default:
		sailLogC("META", "%s %s %s -> %d in %d ms, %d bytes", source, method, base, code, ms, size)
	}
}

// metaVarsNote names the parameters that a provider sends in the request body, so a POST search still shows
// the word it searched for. Only plain values are named; anything else is left out rather than logged.
func metaVarsNote(vars map[string]interface{}) string {
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		switch v := vars[k].(type) {
		case string:
			parts = append(parts, k+"="+v)
		case int:
			parts = append(parts, k+"="+strconv.Itoa(v))
		}
	}
	return strings.Join(parts, "&")
}

func metaGet(ctx context.Context, u string, headers map[string]string, cap int64) ([]byte, int, error) {
	return metaDo(ctx, "GET", u, headers, nil, "", cap)
}

// metaUnreachable marks a request that never got an answer at all: no connection, no name lookup, no
// reply before the deadline. It is kept apart from an answer that came back as an error, because a source
// that could not be reached says nothing about whether the title exists.
type metaUnreachable struct{ err error }

func (e *metaUnreachable) Error() string { return e.err.Error() }
func (e *metaUnreachable) Unwrap() error { return e.err }

// metaDo makes one request and logs it: the address, the parameters, the answer, how long it took and how
// many bytes came back, or the transport error when there was no answer at all.
func metaDo(ctx context.Context, method, u string, headers map[string]string, body []byte, note string, cap int64) ([]byte, int, error) {
	started := time.Now()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		metaRequestLine(ctx, method, u, note, started, 0, 0, err)
		return nil, 0, err
	}
	req.Header.Set("User-Agent", metaUserAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := metaHTTP.Do(req)
	if err != nil {
		werr := &metaUnreachable{err}
		metaRequestLine(ctx, method, u, note, started, 0, 0, werr)
		return nil, 0, werr
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, cap))
	if err != nil {
		metaRequestLine(ctx, method, u, note, started, resp.StatusCode, len(b), err)
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode >= 400 {
		err = fmt.Errorf("the service answered %d", resp.StatusCode)
		metaRequestLine(ctx, method, u, note, started, resp.StatusCode, len(b), err)
		return b, resp.StatusCode, err
	}
	metaRequestLine(ctx, method, u, note, started, resp.StatusCode, len(b), nil)
	return b, resp.StatusCode, nil
}

func (m *mediaMeta) addSource(s string) {
	for _, x := range m.Sources {
		if x == s {
			return
		}
	}
	m.Sources = append(m.Sources, s)
}

func (m *mediaMeta) addRating(source, score string) {
	if score == "" {
		return
	}
	for _, r := range m.Ratings {
		if strings.EqualFold(r.Source, source) {
			return
		}
	}
	m.Ratings = append(m.Ratings, metaRating{Source: source, Score: score})
}

var reHTMLTags = regexp.MustCompile(`<[^>]*>`)

func stripHTML(s string) string {
	return strings.TrimSpace(html.UnescapeString(reHTMLTags.ReplaceAllString(s, "")))
}

func yearOf(date string) string {
	if len(date) >= 4 {
		return date[:4]
	}
	return ""
}

// ---- Cinemeta (Stremio's metadata, keyless) ----

type cinemetaProvider struct{}

func (cinemetaProvider) Name() string   { return "cinemeta" }
func (cinemetaProvider) NeedsKey() bool { return false }

// overridden by tests
var cinemetaBase = "https://v3-cinemeta.strem.io"
var tvmazeBase = "https://api.tvmaze.com"
var jikanBase = "https://api.jikan.moe/v4"
var anilistBase = "https://graphql.anilist.co"

type cinemetaMeta struct {
	ID          string   `json:"id"`
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	Poster      string   `json:"poster"`
	Background  string   `json:"background"`
	Logo        string   `json:"logo"`
	Description string   `json:"description"`
	Year        string   `json:"year"`
	ReleaseInfo string   `json:"releaseInfo"`
	IMDbRating  string   `json:"imdbRating"`
	Genres      []string `json:"genres"`
	Videos      []struct {
		Season    int    `json:"season"`
		Episode   int    `json:"episode"`
		Name      string `json:"name"`
		Overview  string `json:"overview"`
		Thumbnail string `json:"thumbnail"`
	} `json:"videos"`
}

func (cinemetaProvider) searchType(ctx context.Context, kind, title string) ([]metaCandidate, error) {
	u := cinemetaBase + "/catalog/" + kind + "/top/search=" + url.PathEscape(title) + ".json"
	b, _, err := metaGet(ctx, u, nil, 2<<20)
	if err != nil {
		return nil, err
	}
	var r struct {
		Metas []cinemetaMeta `json:"metas"`
	}
	if json.Unmarshal(b, &r) != nil {
		return nil, errors.New("bad answer")
	}
	var out []metaCandidate
	for _, m := range r.Metas {
		if !strings.HasPrefix(m.ID, "tt") {
			continue
		}
		y := m.Year
		if y == "" {
			y = yearOf(m.ReleaseInfo)
		}
		out = append(out, metaCandidate{Source: "cinemeta", ID: m.ID, Kind: kind, Title: m.Name, Year: y, Poster: m.Poster})
	}
	return out, nil
}

func (p cinemetaProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	var out []metaCandidate
	var firstErr error
	reached := 0
	for _, kind := range []string{"movie", "series"} {
		cs, err := p.searchType(ctx, kind, title)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		reached++
		out = append(out, cs...)
	}
	// Both halves have to fail before this counts as no answer. Returning an empty list here would count a
	// dead connection as an answer, and a title nothing knows and a source that could not be reached would
	// look the same to the window.
	if reached == 0 {
		return nil, firstErr
	}
	return out, nil
}

func cinemetaFill(m *mediaMeta, cm *cinemetaMeta, kind string) {
	if m.Title == "" {
		m.Title = cm.Name
	}
	if m.Year == "" {
		m.Year = cm.Year
		if m.Year == "" {
			m.Year = yearOf(cm.ReleaseInfo)
		}
	}
	if m.Plot == "" {
		m.Plot = cm.Description
	}
	if m.Poster == "" {
		m.Poster = cm.Poster
	}
	if m.Background == "" {
		m.Background = cm.Background
	}
	if m.Logo == "" {
		m.Logo = cm.Logo
	}
	if m.IMDbID == "" {
		m.IMDbID = cm.ID
	}
	m.addRating("IMDb", cm.IMDbRating)
	if len(m.Episodes) == 0 && kind == "series" {
		for _, v := range cm.Videos {
			if v.Season < 1 {
				continue
			}
			m.Episodes = append(m.Episodes, metaEpisode{Season: v.Season, Episode: v.Episode, Name: v.Name, Overview: v.Overview, Thumbnail: v.Thumbnail})
		}
	}
}

func (p cinemetaProvider) fetch(ctx context.Context, kind, imdb string) (*cinemetaMeta, error) {
	b, _, err := metaGet(ctx, cinemetaBase+"/meta/"+url.PathEscape(kind)+"/"+url.PathEscape(imdb)+".json", nil, 4<<20)
	if err != nil {
		return nil, err
	}
	var r struct {
		Meta *cinemetaMeta `json:"meta"`
	}
	if json.Unmarshal(b, &r) != nil || r.Meta == nil {
		return nil, errors.New("bad answer")
	}
	return r.Meta, nil
}

func (p cinemetaProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error {
	if c.Kind != "movie" && c.Kind != "series" {
		return errors.New("bad kind")
	}
	cm, err := p.fetch(ctx, c.Kind, c.ID)
	if err != nil {
		return err
	}
	cinemetaFill(m, cm, c.Kind)
	return nil
}

func (p cinemetaProvider) Enrich(ctx context.Context, m *mediaMeta) error {
	if m.IMDbID == "" || (m.Plot != "" && len(m.Episodes) > 0) {
		return nil
	}
	kind := m.Kind
	if kind != "movie" && kind != "series" {
		kind = "series"
	}
	cm, err := p.fetch(ctx, kind, m.IMDbID)
	if err != nil {
		return err
	}
	cinemetaFill(m, cm, kind)
	m.addSource("cinemeta")
	return nil
}

// ---- TVmaze (series, keyless) ----

type tvmazeProvider struct{}

type tvmazeShow struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Premiered string `json:"premiered"`
	Summary   string `json:"summary"`
	Image     *struct {
		Medium   string `json:"medium"`
		Original string `json:"original"`
	} `json:"image"`
	Rating struct {
		Average *float64 `json:"average"`
	} `json:"rating"`
	Externals struct {
		IMDb string `json:"imdb"`
		TVDB int    `json:"thetvdb"`
	} `json:"externals"`
	Embedded *struct {
		Episodes []struct {
			Season  int    `json:"season"`
			Number  int    `json:"number"`
			Name    string `json:"name"`
			Summary string `json:"summary"`
			Image   *struct {
				Medium string `json:"medium"`
			} `json:"image"`
			Rating struct {
				Average *float64 `json:"average"`
			} `json:"rating"`
		} `json:"episodes"`
		Images []struct {
			Type        string `json:"type"`
			Resolutions struct {
				Original struct {
					URL string `json:"url"`
				} `json:"original"`
			} `json:"resolutions"`
		} `json:"images"`
	} `json:"_embedded"`
}

func (tvmazeProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	b, _, err := metaGet(ctx, tvmazeBase+"/search/shows?q="+url.QueryEscape(title), nil, 2<<20)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Show tvmazeShow `json:"show"`
	}
	if json.Unmarshal(b, &rows) != nil {
		return nil, errors.New("bad answer")
	}
	var out []metaCandidate
	for _, r := range rows {
		c := metaCandidate{Source: "tvmaze", ID: fmt.Sprint(r.Show.ID), Kind: "series", Title: r.Show.Name, Year: yearOf(r.Show.Premiered)}
		if r.Show.Image != nil {
			c.Poster = r.Show.Image.Original
		}
		out = append(out, c)
	}
	return out, nil
}

func (p tvmazeProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error {
	b, _, err := metaGet(ctx, tvmazeBase+"/shows/"+url.PathEscape(c.ID)+"?embed[]=episodes&embed[]=images", nil, 6<<20)
	if err != nil {
		return err
	}
	var s tvmazeShow
	if json.Unmarshal(b, &s) != nil {
		return errors.New("bad answer")
	}
	if m.Title == "" {
		m.Title = s.Name
	}
	if m.Year == "" {
		m.Year = yearOf(s.Premiered)
	}
	if m.Plot == "" {
		m.Plot = stripHTML(s.Summary)
	}
	if m.Poster == "" && s.Image != nil {
		m.Poster = s.Image.Original
	}
	if m.IMDbID == "" {
		m.IMDbID = s.Externals.IMDb
	}
	if m.TVDBID == "" && s.Externals.TVDB > 0 {
		m.TVDBID = fmt.Sprint(s.Externals.TVDB)
	}
	if s.Rating.Average != nil {
		m.addRating("TVmaze", fmt.Sprintf("%.1f", *s.Rating.Average))
	}
	if s.Embedded != nil {
		if len(m.Episodes) == 0 {
			for _, e := range s.Embedded.Episodes {
				ep := metaEpisode{Season: e.Season, Episode: e.Number, Name: e.Name, Overview: stripHTML(e.Summary)}
				if e.Image != nil {
					ep.Thumbnail = e.Image.Medium
				}
				if e.Rating.Average != nil {
					ep.Rating = fmt.Sprintf("%.1f", *e.Rating.Average)
				}
				m.Episodes = append(m.Episodes, ep)
			}
		}
		if m.Background == "" {
			for _, im := range s.Embedded.Images {
				if im.Type == "background" && im.Resolutions.Original.URL != "" {
					m.Background = im.Resolutions.Original.URL
					break
				}
			}
		}
	}
	return nil
}

func (tvmazeProvider) Enrich(ctx context.Context, m *mediaMeta) error { return nil }

// ---- Jikan (MyAnimeList, anime, keyless) ----

type jikanProvider struct{}

type jikanAnime struct {
	ID       int      `json:"mal_id"`
	Title    string   `json:"title"`
	TitleEn  string   `json:"title_english"`
	Type     string   `json:"type"`
	Year     int      `json:"year"`
	Synopsis string   `json:"synopsis"`
	Score    *float64 `json:"score"`
	Rating   string   `json:"rating"`
	Images   struct {
		JPG struct {
			Large string `json:"large_image_url"`
		} `json:"jpg"`
	} `json:"images"`
}

func jikanAdult(rating string) bool {
	r := strings.ToLower(rating)
	return strings.Contains(r, "rx") || strings.Contains(r, "r+") || strings.Contains(r, "hentai")
}

func jikanFill(m *mediaMeta, a *jikanAnime) {
	if m.Plot == "" {
		m.Plot = a.Synopsis
	}
	if m.Poster == "" {
		m.Poster = a.Images.JPG.Large
	}
	if a.Score != nil {
		m.addRating("MyAnimeList", fmt.Sprintf("%.2f", *a.Score))
	}
}

func (p jikanProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error {
	b, _, err := metaGet(ctx, jikanBase+"/anime/"+url.PathEscape(c.ID)+"/full", nil, 4<<20)
	if err != nil {
		return err
	}
	var r struct {
		Data jikanAnime `json:"data"`
	}
	if json.Unmarshal(b, &r) != nil {
		return errors.New("bad answer")
	}
	jikanFill(m, &r.Data)
	// episode titles, first page is enough for ordinary shows
	if len(m.Episodes) == 0 && c.Kind == "series" {
		if eb, _, err := metaGet(ctx, jikanBase+"/anime/"+url.PathEscape(c.ID)+"/episodes?page=1", nil, 3<<20); err == nil {
			var er struct {
				Data []struct {
					ID    int    `json:"mal_id"`
					Title string `json:"title"`
				} `json:"data"`
			}
			if json.Unmarshal(eb, &er) == nil {
				for _, e := range er.Data {
					m.Episodes = append(m.Episodes, metaEpisode{Season: 1, Episode: e.ID, Name: e.Title})
				}
			}
		}
	}
	return nil
}

type anilistProvider struct{}

func anilistQuery(ctx context.Context, query string, vars map[string]interface{}, out interface{}) error {
	body, err := json.Marshal(map[string]interface{}{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	answer, _, err := metaDo(ctx, "POST", anilistBase, map[string]string{
		"Content-Type": "application/json",
		"Accept":       "application/json",
	}, body, metaVarsNote(vars), 6<<20)
	if err != nil {
		return err
	}
	return json.Unmarshal(answer, out)
}

type anilistMedia struct {
	ID    int `json:"id"`
	Title struct {
		Romaji  string `json:"romaji"`
		English string `json:"english"`
	} `json:"title"`
	Format      string `json:"format"`
	SeasonYear  int    `json:"seasonYear"`
	IsAdult     bool   `json:"isAdult"`
	Description string `json:"description"`
	CoverImage  struct {
		Large string `json:"large"`
	} `json:"coverImage"`
	BannerImage       string `json:"bannerImage"`
	AverageScore      *int   `json:"averageScore"`
	StreamingEpisodes []struct {
		Title     string `json:"title"`
		Thumbnail string `json:"thumbnail"`
	} `json:"streamingEpisodes"`
}

const anilistSearchQL = `query ($q: String) { Page(perPage: 8) { media(search: $q, type: ANIME) { id title { romaji english } format seasonYear isAdult coverImage { large } } } }`

func (p anilistProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	var r struct {
		Data struct {
			Page struct {
				Media []anilistMedia `json:"media"`
			} `json:"Page"`
		} `json:"data"`
	}
	if err := anilistQuery(ctx, anilistSearchQL, map[string]interface{}{"q": title}, &r); err != nil {
		return nil, err
	}
	var out []metaCandidate
	for _, a := range r.Data.Page.Media {
		kind := "series"
		if strings.EqualFold(a.Format, "MOVIE") {
			kind = "movie"
		}
		t := a.Title.English
		if t == "" {
			t = a.Title.Romaji
		}
		y := ""
		if a.SeasonYear > 0 {
			y = fmt.Sprint(a.SeasonYear)
		}
		out = append(out, metaCandidate{Source: "anilist", ID: fmt.Sprint(a.ID), Kind: kind, Title: t, Year: y, Poster: a.CoverImage.Large, Adult: a.IsAdult})
	}
	return out, nil
}

const anilistMetaQL = `query ($id: Int) { Media(id: $id, type: ANIME) { id title { romaji english } format seasonYear isAdult description(asHtml: false) coverImage { large } bannerImage averageScore streamingEpisodes { title thumbnail } } }`

func (p anilistProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error {
	var r struct {
		Data struct {
			Media anilistMedia `json:"Media"`
		} `json:"data"`
	}
	id := 0
	fmt.Sscan(c.ID, &id)
	if id <= 0 {
		return errors.New("bad id")
	}
	if err := anilistQuery(ctx, anilistMetaQL, map[string]interface{}{"id": id}, &r); err != nil {
		return err
	}
	a := r.Data.Media
	if m.Title == "" {
		m.Title = a.Title.English
		if m.Title == "" {
			m.Title = a.Title.Romaji
		}
	}
	if m.Year == "" && a.SeasonYear > 0 {
		m.Year = fmt.Sprint(a.SeasonYear)
	}
	if m.Plot == "" {
		m.Plot = a.Description
	}
	if m.Poster == "" {
		m.Poster = a.CoverImage.Large
	}
	if m.Background == "" {
		m.Background = a.BannerImage
	}
	if a.AverageScore != nil {
		m.addRating("AniList", fmt.Sprintf("%d%%", *a.AverageScore))
	}
	if len(m.Episodes) == 0 {
		for i, e := range a.StreamingEpisodes {
			m.Episodes = append(m.Episodes, metaEpisode{Season: 1, Episode: i + 1, Name: e.Title, Thumbnail: e.Thumbnail})
		}
	}
	return nil
}

func (jikanProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	u := jikanBase + "/anime?q=" + url.QueryEscape(title) + "&limit=8&sfw=false"
	b, _, err := metaGet(ctx, u, nil, 3<<20)
	if err != nil {
		return nil, err
	}
	var r struct {
		Data []jikanAnime `json:"data"`
	}
	if json.Unmarshal(b, &r) != nil {
		return nil, errors.New("bad answer")
	}
	var out []metaCandidate
	for _, a := range r.Data {
		kind := "series"
		if strings.EqualFold(a.Type, "movie") {
			kind = "movie"
		}
		t := a.TitleEn
		if t == "" {
			t = a.Title
		}
		y := ""
		if a.Year > 0 {
			y = fmt.Sprint(a.Year)
		}
		out = append(out, metaCandidate{Source: "myanimelist", ID: fmt.Sprint(a.ID), Kind: kind, Title: t, Year: y, Poster: a.Images.JPG.Large, Adult: jikanAdult(a.Rating)})
	}
	return out, nil
}
