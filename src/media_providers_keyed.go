package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

// The keyed metadata providers: they answer only after the user saves his own free key in Settings.
// Keys are stored sealed on disk and are sent only to their own service.

// ---- TMDB ----

type tmdbProvider struct{ key string }

func (tmdbProvider) Name() string   { return "tmdb" }
func (tmdbProvider) NeedsKey() bool { return true }

var tmdbBase = "https://api.themoviedb.org/3"

const tmdbImg = "https://image.tmdb.org/t/p/"

func tmdbPoster(p string) string {
	if p == "" {
		return ""
	}
	return tmdbImg + "w500" + p
}

func (p tmdbProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	u := tmdbBase + "/search/multi?api_key=" + url.QueryEscape(p.key) + "&query=" + url.QueryEscape(title) + "&include_adult=false"
	b, _, err := metaGet(ctx, u, nil, 3<<20)
	if err != nil {
		return nil, err
	}
	var r struct {
		Results []struct {
			MediaType string `json:"media_type"`
			ID        int    `json:"id"`
			Title     string `json:"title"`
			Name      string `json:"name"`
			Release   string `json:"release_date"`
			FirstAir  string `json:"first_air_date"`
			Poster    string `json:"poster_path"`
			Adult     bool   `json:"adult"`
		} `json:"results"`
	}
	if json.Unmarshal(b, &r) != nil {
		return nil, errors.New("bad answer")
	}
	var out []metaCandidate
	for _, x := range r.Results {
		var kind, t, d string
		switch x.MediaType {
		case "movie":
			kind, t, d = "movie", x.Title, x.Release
		case "tv":
			kind, t, d = "series", x.Name, x.FirstAir
		default:
			continue
		}
		out = append(out, metaCandidate{Source: "tmdb", ID: kind + ":" + fmt.Sprint(x.ID), Kind: kind, Title: t, Year: yearOf(d), Poster: tmdbPoster(x.Poster), Adult: x.Adult})
	}
	return out, nil
}

type tmdbImages struct {
	Backdrops []struct {
		Path string `json:"file_path"`
	} `json:"backdrops"`
	Logos []struct {
		Path string `json:"file_path"`
	} `json:"logos"`
	Posters []struct {
		Path string `json:"file_path"`
	} `json:"posters"`
}

func (p tmdbProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error {
	parts := strings.SplitN(c.ID, ":", 2)
	if len(parts) != 2 {
		return errors.New("bad id")
	}
	kind, id := parts[0], parts[1]
	// Search stores a series as "series:<id>" (Sail's kind word), but TMDB's endpoint is /tv/<id>:
	// asking for /series/<id> 404s, so a TMDB series could never lead a match.
	apiKind := kind
	switch kind {
	case "movie":
	case "series", "tv":
		apiKind = "tv"
	default:
		return errors.New("bad id")
	}
	u := tmdbBase + "/" + apiKind + "/" + url.PathEscape(id) + "?api_key=" + url.QueryEscape(p.key) + "&append_to_response=images,external_ids&include_image_language=en,null"
	b, _, err := metaGet(ctx, u, nil, 4<<20)
	if err != nil {
		return err
	}
	var r struct {
		Title    string  `json:"title"`
		Name     string  `json:"name"`
		Overview string  `json:"overview"`
		Release  string  `json:"release_date"`
		FirstAir string  `json:"first_air_date"`
		Poster   string  `json:"poster_path"`
		Backdrop string  `json:"backdrop_path"`
		Vote     float64 `json:"vote_average"`
		Adult    bool    `json:"adult"`
		IMDbID   string  `json:"imdb_id"`
		Seasons  []struct {
			Number int `json:"season_number"`
		} `json:"seasons"`
		Images     tmdbImages `json:"images"`
		ExternalID struct {
			IMDb string `json:"imdb_id"`
			TVDB int    `json:"tvdb_id"`
		} `json:"external_ids"`
	}
	if json.Unmarshal(b, &r) != nil {
		return errors.New("bad answer")
	}
	if m.Title == "" {
		m.Title = r.Title
		if m.Title == "" {
			m.Title = r.Name
		}
	}
	if m.Year == "" {
		m.Year = yearOf(r.Release)
		if m.Year == "" {
			m.Year = yearOf(r.FirstAir)
		}
	}
	if m.Plot == "" {
		m.Plot = r.Overview
	}
	if m.Poster == "" {
		m.Poster = tmdbPoster(r.Poster)
	}
	if m.Background == "" && r.Backdrop != "" {
		m.Background = tmdbImg + "w1280" + r.Backdrop
	}
	if m.Logo == "" && len(r.Images.Logos) > 0 {
		m.Logo = tmdbImg + "w500" + r.Images.Logos[0].Path
	}
	if m.IMDbID == "" {
		m.IMDbID = r.IMDbID
		if m.IMDbID == "" {
			m.IMDbID = r.ExternalID.IMDb
		}
	}
	if m.TVDBID == "" && r.ExternalID.TVDB > 0 {
		m.TVDBID = fmt.Sprint(r.ExternalID.TVDB)
	}
	if r.Vote > 0 {
		m.addRating("TMDb", fmt.Sprintf("%.1f", r.Vote))
	}
	if r.Adult {
		m.Adult = true
	}
	// episodes, one call per season (ordinary shows have a handful)
	if apiKind == "tv" && len(m.Episodes) == 0 {
		for _, s := range r.Seasons {
			if s.Number < 1 {
				continue
			}
			su := tmdbBase + "/tv/" + url.PathEscape(id) + "/season/" + fmt.Sprint(s.Number) + "?api_key=" + url.QueryEscape(p.key)
			sb, _, err := metaGet(ctx, su, nil, 4<<20)
			if err != nil {
				continue
			}
			var sr struct {
				Episodes []struct {
					Season   int     `json:"season_number"`
					Number   int     `json:"episode_number"`
					Name     string  `json:"name"`
					Overview string  `json:"overview"`
					Still    string  `json:"still_path"`
					Vote     float64 `json:"vote_average"`
				} `json:"episodes"`
			}
			if json.Unmarshal(sb, &sr) != nil {
				continue
			}
			for _, e := range sr.Episodes {
				ep := metaEpisode{Season: e.Season, Episode: e.Number, Name: e.Name, Overview: e.Overview}
				if e.Still != "" {
					ep.Thumbnail = tmdbImg + "w300" + e.Still
				}
				if e.Vote > 0 {
					ep.Rating = fmt.Sprintf("%.1f", e.Vote)
				}
				m.Episodes = append(m.Episodes, ep)
			}
		}
	}
	return nil
}

func (tmdbProvider) Enrich(ctx context.Context, m *mediaMeta) error { return nil }

// ---- MDBList (ratings aggregator) ----

type mdblistProvider struct{ key string }

var mdblistNames = map[string]string{
	"imdb": "IMDb", "tmdb": "TMDb", "trakt": "Trakt", "letterboxd": "Letterboxd",
	"tomatoes": "Rotten Tomatoes", "metacritic": "Metacritic", "myanimelist": "MyAnimeList",
	"rogerebert": "Roger Ebert", "commonsense": "Common Sense",
}

func (mdblistProvider) enrichOnly() bool { return true }

func (p mdblistProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	// MDBList matches by IMDb id; title search is left to the other providers. enrichOnly keeps
	// this empty success from counting as a source that answered.
	return nil, nil
}

func (p mdblistProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error {
	return errors.New("mdblist cannot lead a match")
}

func (p mdblistProvider) Enrich(ctx context.Context, m *mediaMeta) error {
	if m.IMDbID == "" {
		return nil
	}
	u := mdblistBase + "/?apikey=" + url.QueryEscape(p.key) + "&i=" + url.QueryEscape(m.IMDbID)
	b, _, err := metaGet(ctx, u, nil, 1<<20)
	if err != nil {
		return err
	}
	var r struct {
		Ratings []struct {
			Source string      `json:"source"`
			Value  interface{} `json:"value"`
		} `json:"ratings"`
	}
	if json.Unmarshal(b, &r) != nil {
		return errors.New("bad answer")
	}
	added := false
	for _, x := range r.Ratings {
		name := mdblistNames[strings.ToLower(x.Source)]
		if name == "" {
			name = x.Source
		}
		score := ""
		switch v := x.Value.(type) {
		case float64:
			score = fmt.Sprintf("%g", v)
		case string:
			score = v
		}
		if score != "" && score != "0" {
			before := len(m.Ratings)
			m.addRating(name, score)
			added = added || len(m.Ratings) > before
		}
	}
	if added {
		m.addSource("mdblist")
	}
	return nil
}

// ---- TVDB ----

type tvdbProvider struct {
	key     string
	mu      sync.Mutex
	token   string
	tokenAt time.Time
}

func (*tvdbProvider) Name() string   { return "tvdb" }
func (*tvdbProvider) NeedsKey() bool { return true }

var tvdbBase = "https://api4.thetvdb.com/v4"

var mdblistBase = "https://api.mdblist.com"
var fanartBase = "https://webservice.fanart.tv/v3"
var omdbBase = "https://www.omdbapi.com/"

func (p *tvdbProvider) login(ctx context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.token != "" && time.Since(p.tokenAt) < 20*24*time.Hour {
		return p.token, nil
	}
	answer, code, err := metaDo(ctx, "POST", tvdbBase+"/login", map[string]string{
		"Content-Type": "application/json",
	}, []byte(`{"apikey":`+strconvQ(p.key)+`}`), "", 1<<20)
	if err != nil {
		return "", err
	}
	if code != 200 {
		return "", fmt.Errorf("the service answered %d", code)
	}
	var r struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if json.Unmarshal(answer, &r) != nil || r.Data.Token == "" {
		return "", errors.New("bad answer")
	}
	p.token, p.tokenAt = r.Data.Token, time.Now()
	return p.token, nil
}

func strconvQ(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func (p *tvdbProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	tok, err := p.login(ctx)
	if err != nil {
		return nil, err
	}
	u := tvdbBase + "/search?query=" + url.QueryEscape(title) + "&limit=10"
	b, _, err := metaGet(ctx, u, map[string]string{"Authorization": "Bearer " + tok}, 3<<20)
	if err != nil {
		return nil, err
	}
	var r struct {
		Data []struct {
			ID    string `json:"tvdb_id"`
			Type  string `json:"type"` // series | movie
			Name  string `json:"name"`
			Year  string `json:"year"`
			Image string `json:"image_url"`
		} `json:"data"`
	}
	if json.Unmarshal(b, &r) != nil {
		return nil, errors.New("bad answer")
	}
	var out []metaCandidate
	for _, x := range r.Data {
		kind := "series"
		if x.Type == "movie" {
			kind = "movie"
		} else if x.Type != "series" {
			continue
		}
		out = append(out, metaCandidate{Source: "tvdb", ID: kind + ":" + x.ID, Kind: kind, Title: x.Name, Year: x.Year, Poster: x.Image})
	}
	return out, nil
}

func (p *tvdbProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error {
	parts := strings.SplitN(c.ID, ":", 2)
	if len(parts) != 2 {
		return errors.New("bad id")
	}
	tok, err := p.login(ctx)
	if err != nil {
		return err
	}
	kind, id := parts[0], parts[1]
	var path string
	switch kind {
	case "series":
		path = "/series/" + url.PathEscape(id) + "/extended"
	case "movie":
		path = "/movies/" + url.PathEscape(id) + "/extended"
	default:
		return errors.New("bad id")
	}
	b, _, err := metaGet(ctx, tvdbBase+path, map[string]string{"Authorization": "Bearer " + tok}, 4<<20)
	if err != nil {
		return err
	}
	var r struct {
		Data struct {
			Name      string  `json:"name"`
			Year      string  `json:"year"`
			Overview  string  `json:"overview"`
			Image     string  `json:"image"`
			Score     float64 `json:"score"`
			RemoteIDs []struct {
				ID   string `json:"id"`
				Type int    `json:"type"`
			} `json:"remoteIds"`
			Episodes []struct {
				Season   int    `json:"seasonNumber"`
				Number   int    `json:"number"`
				Name     string `json:"name"`
				Overview string `json:"overview"`
				Image    string `json:"image"`
			} `json:"episodes"`
		} `json:"data"`
	}
	if json.Unmarshal(b, &r) != nil {
		return errors.New("bad answer")
	}
	d := r.Data
	if m.Title == "" {
		m.Title = d.Name
	}
	if m.Year == "" {
		m.Year = d.Year
	}
	if m.Plot == "" {
		m.Plot = d.Overview
	}
	if m.Poster == "" {
		m.Poster = d.Image
	}
	if m.TVDBID == "" {
		m.TVDBID = id
	}
	for _, rid := range d.RemoteIDs {
		if rid.Type == 2 && m.IMDbID == "" { // 2 = IMDb
			m.IMDbID = rid.ID
		}
	}
	if d.Score > 0 {
		m.addRating("TVDB", fmt.Sprintf("%g", d.Score))
	}
	if len(m.Episodes) == 0 {
		for _, e := range d.Episodes {
			if e.Season < 1 {
				continue
			}
			m.Episodes = append(m.Episodes, metaEpisode{Season: e.Season, Episode: e.Number, Name: e.Name, Overview: e.Overview, Thumbnail: e.Image})
		}
	}
	return nil
}

func (p *tvdbProvider) Enrich(ctx context.Context, m *mediaMeta) error { return nil }

// ---- Fanart.tv (HD artwork and logos) ----

type fanartProvider struct{ key string }

func (fanartProvider) enrichOnly() bool { return true }

func (p fanartProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	// Artwork only; enrichOnly keeps this empty success from counting as a source that answered.
	return nil, nil
}

func (p fanartProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error {
	return errors.New("fanart cannot lead a match")
}

func fanartPick(rows []struct {
	URL   string `json:"url"`
	Lang  string `json:"lang"`
	Likes string `json:"likes"`
}) string {
	best, bestScore := "", -1
	for _, r := range rows {
		likes := 0
		fmt.Sscan(r.Likes, &likes)
		sc := likes
		if r.Lang == "en" {
			sc += 100000
		}
		if sc > bestScore {
			best, bestScore = r.URL, sc
		}
	}
	return best
}

func (p fanartProvider) Enrich(ctx context.Context, m *mediaMeta) error {
	var u string
	switch {
	case m.Kind == "movie" && m.IMDbID != "":
		u = fanartBase + "/movies/" + url.PathEscape(m.IMDbID) + "?api_key=" + url.QueryEscape(p.key)
	case m.TVDBID != "":
		u = fanartBase + "/tv/" + url.PathEscape(m.TVDBID) + "?api_key=" + url.QueryEscape(p.key)
	default:
		return nil
	}
	b, _, err := metaGet(ctx, u, nil, 3<<20)
	if err != nil {
		return err
	}
	type art struct {
		URL   string `json:"url"`
		Lang  string `json:"lang"`
		Likes string `json:"likes"`
	}
	var r struct {
		HDLogo     []art `json:"hdmovielogo"`
		Logo       []art `json:"movielogo"`
		HDTVLogo   []art `json:"hdtvlogo"`
		ClearLogo  []art `json:"clearlogo"`
		Background []art `json:"moviebackground"`
		ShowBG     []art `json:"showbackground"`
		Thumb      []art `json:"moviethumb"`
	}
	if json.Unmarshal(b, &r) != nil {
		return errors.New("bad answer")
	}
	toPairs := func(rows []art) []struct {
		URL   string `json:"url"`
		Lang  string `json:"lang"`
		Likes string `json:"likes"`
	} {
		out := make([]struct {
			URL   string `json:"url"`
			Lang  string `json:"lang"`
			Likes string `json:"likes"`
		}, len(rows))
		for i, x := range rows {
			out[i].URL, out[i].Lang, out[i].Likes = x.URL, x.Lang, x.Likes
		}
		return out
	}
	added := false
	// Fanart is the logo and background specialist: its art wins over the general providers.
	if logo := fanartPick(toPairs(append(append(append(r.HDLogo, r.HDTVLogo...), r.Logo...), r.ClearLogo...))); logo != "" {
		m.Logo = logo
		added = true
	}
	if bg := fanartPick(toPairs(append(r.Background, r.ShowBG...))); bg != "" {
		m.Background = bg
		added = true
	}
	if added {
		m.addSource("fanart")
	}
	return nil
}

// ---- OMDb ----

type omdbProvider struct{ key string }

// omdbAnswerError reads OMDb's own verdict: it answers HTTP 200 with Response:"False" and an Error
// text for a bad key, a used-up limit and a title it does not know. Only the last is an honest
// empty answer (notFound); the rest are errors, so a wrong key is never shown as "no such title".
func omdbAnswerError(response, errText string) (notFound bool, err error) {
	if !strings.EqualFold(response, "False") {
		return false, nil
	}
	e := strings.ToLower(errText)
	if strings.Contains(e, "not found") {
		return true, nil
	}
	if errText == "" {
		errText = "the service refused the request"
	}
	return false, fmt.Errorf("omdb: %s", errText)
}

func (p omdbProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	u := omdbBase + "?apikey=" + url.QueryEscape(p.key) + "&s=" + url.QueryEscape(title)
	if year > 0 {
		u += "&y=" + fmt.Sprint(year)
	}
	b, _, err := metaGet(ctx, u, nil, 2<<20)
	if err != nil {
		return nil, err
	}
	var r struct {
		Search []struct {
			Title  string `json:"Title"`
			Year   string `json:"Year"`
			IMDb   string `json:"imdbID"`
			Type   string `json:"Type"`
			Poster string `json:"Poster"`
		} `json:"Search"`
		Response string `json:"Response"`
		Error    string `json:"Error"`
	}
	if json.Unmarshal(b, &r) != nil {
		return nil, errors.New("bad answer")
	}
	if notFound, err := omdbAnswerError(r.Response, r.Error); err != nil {
		return nil, err
	} else if notFound {
		return nil, nil
	}
	var out []metaCandidate
	for _, x := range r.Search {
		kind := "movie"
		if x.Type == "series" {
			kind = "series"
		} else if x.Type != "movie" {
			continue
		}
		poster := x.Poster
		if poster == "N/A" {
			poster = ""
		}
		out = append(out, metaCandidate{Source: "omdb", ID: x.IMDb, Kind: kind, Title: x.Title, Year: yearOf(x.Year), Poster: poster})
	}
	return out, nil
}

func (p omdbProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error {
	b, _, err := metaGet(ctx, omdbBase+"?apikey="+url.QueryEscape(p.key)+"&i="+url.QueryEscape(c.ID)+"&plot=full", nil, 1<<20)
	if err != nil {
		return err
	}
	var r struct {
		Title   string `json:"Title"`
		Year    string `json:"Year"`
		Plot    string `json:"Plot"`
		Poster  string `json:"Poster"`
		Ratings []struct {
			Source string `json:"Source"`
			Value  string `json:"Value"`
		} `json:"Ratings"`
		Response string `json:"Response"`
		Error    string `json:"Error"`
	}
	if json.Unmarshal(b, &r) != nil {
		return errors.New("bad answer")
	}
	if _, err := omdbAnswerError(r.Response, r.Error); err != nil {
		return err
	} else if strings.EqualFold(r.Response, "False") {
		return errors.New("omdb: not found")
	}
	if m.Title == "" {
		m.Title = r.Title
	}
	if m.Year == "" {
		m.Year = yearOf(r.Year)
	}
	if m.Plot == "" && r.Plot != "N/A" {
		m.Plot = r.Plot
	}
	if m.Poster == "" && r.Poster != "N/A" {
		m.Poster = r.Poster
	}
	if m.IMDbID == "" {
		m.IMDbID = c.ID
	}
	for _, x := range r.Ratings {
		name := x.Source
		if name == "Internet Movie Database" {
			name = "IMDb"
		}
		m.addRating(name, x.Value)
	}
	return nil
}
