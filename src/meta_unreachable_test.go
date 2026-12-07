package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A Cinemeta that cannot be reached must report a failure, not an empty answer.
func TestCinemetaSearchReportsUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer srv.Close()
	old := cinemetaBase
	cinemetaBase = srv.URL
	defer func() { cinemetaBase = old }()
	cs, err := cinemetaProvider{}.Search(context.Background(), "reacher", 0)
	if err == nil {
		t.Fatalf("a source that answered nothing must report a failure, got %d candidate(s) and no error", len(cs))
	}
}

// One half answering is still an answer: the series list must survive the movie list failing.
func TestCinemetaSearchKeepsHalfAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/catalog/series/top/search=reacher.json" {
			json.NewEncoder(w).Encode(map[string]any{"metas": []map[string]any{
				{"id": "tt9288030", "type": "series", "name": "Reacher", "releaseInfo": "2022-2022"},
			}})
			return
		}
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer srv.Close()
	old := cinemetaBase
	cinemetaBase = srv.URL
	defer func() { cinemetaBase = old }()
	cs, err := cinemetaProvider{}.Search(context.Background(), "reacher", 0)
	if err != nil || len(cs) != 1 || cs[0].ID != "tt9288030" {
		t.Fatalf("half answer: %+v %v", cs, err)
	}
}

// Every source failing is counted as no answer at all, which is what puts the connection message on the card
// instead of the "none of the sources know this title" message.
func TestMetaSearchCountsFailuresAsNoAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer srv.Close()
	old := cinemetaBase
	cinemetaBase = srv.URL
	defer func() { cinemetaBase = old }()
	dead := &fakeProvider{name: "dead", searchErr: errors.New("context deadline exceeded")}
	cands, answered, asked, _ := metaSearch(context.Background(), []metaProvider{cinemetaProvider{}, dead}, "", "Reacher", 0, false)
	if answered != 0 || asked != 2 || len(cands) != 0 {
		t.Fatalf("answered=%d asked=%d cands=%d, want 0 answered of 2", answered, asked, len(cands))
	}
	if got := metaFailReason(0, answered, nil); got != "noanswer" {
		t.Fatalf("reason %q, want noanswer so the card says no source answered", got)
	}
}
