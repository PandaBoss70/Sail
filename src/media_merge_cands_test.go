package main

import "testing"

// The same series found at several providers is one row in the picker, with the providers listed under it, instead
// of one row per provider for the user to tell apart.
func TestMergeMetaCandidatesFoldsProvidersIntoOneRow(t *testing.T) {
	in := []metaCandidate{
		{Source: "tmdb", ID: "1", Kind: "series", Title: "Fear the Walking Dead", Year: "2015"},
		{Source: "tvemaze", ID: "2", Kind: "series", Title: "Fear the Walking Dead", Year: "2015"},
		{Source: "cinemeta", ID: "3", Kind: "series", Title: "fear the walking dead", Year: "2015"},
		{Source: "omdb", ID: "4", Kind: "series", Title: "Fear the Walking Dead", Year: "2015"},
		{Source: "imdb", ID: "5", Kind: "series", Title: "Fear the Walking Dead", Year: "2015"},
		{Source: "tmdb", ID: "6", Kind: "movie", Title: "Fear the Walking Dead", Year: "2015"},
		{Source: "tmdb", ID: "7", Kind: "series", Title: "Fear the Walking Dead", Year: "2016"},
	}
	got := mergeMetaCandidates(in)
	if len(got) != 3 {
		t.Fatalf("kept %d rows, want 3 (series 2015, movie 2015, series 2016): %+v", len(got), got)
	}
	first := got[0]
	if first.Source != "tmdb" || first.ID != "1" {
		t.Fatalf("the best ranked row must win, got %q %q", first.Source, first.ID)
	}
	want := []string{"tmdb", "tvemaze", "cinemeta", "omdb", "imdb"}
	if len(first.Sources) != len(want) {
		t.Fatalf("providers under the row: %v", first.Sources)
	}
	for i, w := range want {
		if first.Sources[i] != w {
			t.Fatalf("providers under the row: %v", first.Sources)
		}
	}
	if len(got[1].Sources) != 0 || len(got[2].Sources) != 0 {
		t.Fatalf("a row that was alone must carry no provider list: %+v", got[1:])
	}
}
