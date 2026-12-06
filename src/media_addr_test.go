package main

import "testing"

func TestMetaAddress(t *testing.T) {
	cases := []struct {
		in, base, params string
	}{
		{"https://v3-cinemeta.strem.io/catalog/series/top/search=Reacher.json", "https://v3-cinemeta.strem.io/catalog/series/top/search=Reacher.json", ""},
		{"https://api.tvmaze.com/search/shows?q=Reacher", "https://api.tvmaze.com/search/shows", "q=Reacher"},
		{"https://api.jikan.moe/v4/anime?q=Reacher&limit=8&sfw=false", "https://api.jikan.moe/v4/anime", "q=Reacher&limit=8&sfw=false"},
		{"https://api.themoviedb.org/3/search/multi?api_key=abc123&query=Reacher", "https://api.themoviedb.org/3/search/multi", "api_key=redacted&query=Reacher"},
		{"https://api.example.com/x?apikey=abc123&token=zzz&q=Dune", "https://api.example.com/x", "apikey=redacted&token=redacted&q=Dune"},
	}
	for _, c := range cases {
		base, params := metaAddress(c.in)
		if base != c.base || params != c.params {
			t.Errorf("metaAddress(%q) = %q, %q; want %q, %q", c.in, base, params, c.base, c.params)
		}
	}
}
