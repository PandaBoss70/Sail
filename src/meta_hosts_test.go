package main

import "testing"

// The image route only fetches artwork from hosts Sail knows, and every provider's own artwork host has to be
// on that list or its poster and backdrop never reach the page.
func TestMetaImageHosts(t *testing.T) {
	allowed := []string{
		"https://images.metahub.space/poster/medium/tt1.jpg",
		"https://episodes.metahub.space/a.jpg",
		"https://static.tvmaze.com/uploads/images/original_untouched/1/2.jpg",
		"https://image.tmdb.org/t/p/w1280/x.jpg",
		"https://cdn.myanimelist.net/images/anime/1.jpg",
		"https://s4.anilist.co/file/anilistcdn/media/anime/cover/1.jpg",
		"https://artworks.thetvdb.com/banners/x.jpg",
		"https://assets.fanart.tv/fanart/x.jpg",
		"https://m.media-amazon.com/images/M/x.jpg",
		"https://ia.media-imdb.com/images/M/x.jpg",
	}
	for _, u := range allowed {
		if !metaImageHostOK(u) {
			t.Errorf("refused a provider artwork address: %s", u)
		}
	}
	refused := []string{
		"",
		"https://evil.example/x.jpg",
		"http://images.metahub.space/x.jpg", // not https
		"https://images.metahub.space.evil.example/x.jpg", // host suffix trick
		"https://images.metahub.space@evil.example/x.jpg",
		"https://example.com/https://images.metahub.space/x.jpg",
	}
	for _, u := range refused {
		if metaImageHostOK(u) {
			t.Errorf("allowed an address it should not fetch: %s", u)
		}
	}
}
