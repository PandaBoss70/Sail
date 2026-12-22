package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// ThePornDB is the adult metadata source. It is not part of the ordinary provider list: it joins the
// registry only while the mature-results setting is on and the user has saved his own free API token.
// With the setting off it is never asked and its results never appear anywhere. The token is stored
// sealed on disk like the other keys and is sent as a bearer token to api.theporndb.net only.

type tpdbProvider struct{ key string }

func (tpdbProvider) Name() string   { return "theporndb" }
func (tpdbProvider) NeedsKey() bool { return true }

var tpdbBase = "https://api.theporndb.net"

// ThePornDB tokens carry a separator between an id and the secret part.
var tpdbKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._\-|]{8,200}$`)

type tpdbImageSet struct {
	Full   string `json:"full"`
	Large  string `json:"large"`
	Medium string `json:"medium"`
	Small  string `json:"small"`
}

// tpdbResource is one scene or movie as ThePornDB describes it.
type tpdbResource struct {
	ID          string       `json:"id"`
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Date        string       `json:"date"`
	Rating      float64      `json:"rating"`
	Image       string       `json:"image"`
	BackImage   string       `json:"back_image"`
	PosterImage string       `json:"poster_image"`
	Poster      string       `json:"poster"`
	Background  tpdbImageSet `json:"background"`
	Posters     tpdbImageSet `json:"posters"`
}

func (r tpdbResource) poster() string {
	for _, u := range []string{r.PosterImage, r.Poster, r.Posters.Large, r.Image} {
		if strings.TrimSpace(u) != "" {
			return u
		}
	}
	return ""
}

func (r tpdbResource) background() string {
	for _, u := range []string{r.Background.Large, r.Background.Full, r.BackImage, r.Image} {
		if strings.TrimSpace(u) != "" {
			return u
		}
	}
	return ""
}

func (p tpdbProvider) headers() map[string]string {
	return map[string]string{
		"Authorization": "Bearer " + p.key,
		"Accept":        "application/json",
	}
}

// tpdbSearch asks for scenes that parse to the given title, newest match first by relevance.
func (p tpdbProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	if strings.TrimSpace(title) == "" {
		return nil, nil
	}
	u := tpdbBase + "/scenes?parse=" + url.QueryEscape(title) + "&per_page=8"
	if year > 0 {
		u += "&year=" + itoa(year)
	}
	b, _, err := metaGet(ctx, u, p.headers(), 4<<20)
	if err != nil {
		return nil, err
	}
	var r struct {
		Data []tpdbResource `json:"data"`
	}
	if json.Unmarshal(b, &r) != nil {
		return nil, errors.New("bad answer")
	}
	out := make([]metaCandidate, 0, len(r.Data))
	for _, x := range r.Data {
		if x.ID == "" || strings.TrimSpace(x.Title) == "" {
			continue
		}
		out = append(out, metaCandidate{
			Source: "theporndb",
			ID:     x.ID,
			Kind:   "movie",
			Title:  stripHTML(x.Title),
			Year:   yearOf(x.Date),
			// The exact release day is what tells one scene of a site from the next, so it travels with
			// the candidate and the lookup compares it with the name's own date.
			Date:   strings.TrimSpace(x.Date),
			Poster: x.poster(),
			Adult:  true,
		})
	}
	return out, nil
}

// Meta fills the merged record from the full scene record.
func (p tpdbProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error {
	b, _, err := metaGet(ctx, tpdbBase+"/scenes/"+url.PathEscape(c.ID), p.headers(), 4<<20)
	if err != nil {
		return err
	}
	var r struct {
		Data *tpdbResource `json:"data"`
	}
	if json.Unmarshal(b, &r) != nil {
		return errors.New("bad answer")
	}
	if r.Data == nil {
		return errMetaNoMatch
	}
	x := *r.Data
	if m.Title == "" {
		m.Title = stripHTML(x.Title)
	}
	if m.Year == "" {
		m.Year = yearOf(x.Date)
	}
	if m.Plot == "" {
		m.Plot = stripHTML(x.Description)
	}
	if m.Poster == "" {
		m.Poster = x.poster()
	}
	if m.Background == "" {
		m.Background = x.background()
	}
	if x.Rating > 0 {
		m.addRating("ThePornDB", fmt.Sprintf("%.1f", x.Rating))
	}
	m.Adult = true
	return nil
}

// Enrich leaves the record alone: this source answers only for the titles it matched itself, so it
// never fills fields on a match that came from another provider.
func (tpdbProvider) Enrich(ctx context.Context, m *mediaMeta) error { return nil }
