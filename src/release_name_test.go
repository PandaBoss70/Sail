package main

import "testing"

// The names below are the ones that matter: the user's own test cases, the shapes that used to break
// (Mad Max losing its Max, 1923 read as a year, the episode name glued to the show title, an anime
// absolute episode), and an adult release whose identity is site plus performers.
func TestParseReleaseNameFields(t *testing.T) {
	cases := []struct {
		in                     string
		title                  string
		year, season, ep, ep2  int
		quality, source, codec string
		group                  string
	}{
		// The user's own cases.
		{"Reacher.S04E04.720p.x264-FENIX", "Reacher", 0, 4, 4, 0, "720p", "", "x264", "FENIX"},
		{"Clayface.2026.1080p.WEBRip.AAC5.1.HEVC.10bit-MRWHISKERS.mkv", "Clayface", 2026, 0, 0, 0, "1080p", "WEBRip", "HEVC", "MRWHISKERS"},
		// A title that is only a year keeps it; a title followed by a year takes the year.
		{"1923.S02E01.1080p.AMZN.WEB-DL.DDP5.1.H.264-FLUX", "1923", 0, 2, 1, 0, "1080p", "AMZN", "h264", "FLUX"},
		{"1917.2019.1080p.BluRay.x264-SPARKS", "1917", 2019, 0, 0, 0, "1080p", "BluRay", "x264", "SPARKS"},
		{"The.100.S07E01.1080p.WEB.h264-GRP", "The 100", 0, 7, 1, 0, "1080p", "WEB", "h264", "GRP"},
		// Words that look like tags but belong to the title.
		{"Mad.Max.Fury.Road.2015.1080p.BluRay.x264-SPARKS", "Mad Max Fury Road", 2015, 0, 0, 0, "1080p", "BluRay", "x264", "SPARKS"},
		{"Mad.Max.2015.720p.WEB-DL", "Mad Max", 2015, 0, 0, 0, "720p", "WEB", "", ""},
		{"House.of.the.Dragon.S02E01.1080p.MAX.WEB-DL.DDP5.1.H.264-FLUX", "House of the Dragon", 0, 2, 1, 0, "1080p", "WEB", "h264", "FLUX"},
		// The episode's own name never joins the show title.
		{"Game.of.Thrones.S08E03.The.Long.Night.2019.1080p.AMZN.WEB-DL.x264-MKV", "Game of Thrones", 2019, 8, 3, 0, "1080p", "AMZN", "x264", ""},
		{"Doctor.Who.2005.S01E01.1080p.BluRay.x264-GRP", "Doctor Who", 2005, 1, 1, 0, "1080p", "BluRay", "x264", "GRP"},
		// Ranges, alternative markers, bracketed tags, anime numbering.
		{"Series.S02E01E02.1080p.WEB.h264-GROUP", "Series", 0, 2, 1, 2, "1080p", "WEB", "h264", "GROUP"},
		{"Show Name 1x04 HDTV x264", "Show Name", 0, 1, 4, 0, "", "HDTV", "x264", ""},
		{"Movie (2021) [1080p] [WEBRip] [5.1]", "Movie", 2021, 0, 0, 0, "1080p", "WEBRip", "", ""},
		{"My.Show.S01E12.720p.HDTV.x264[ettv]", "My Show", 0, 1, 12, 0, "720p", "HDTV", "x264", ""},
		{"[SubsPlease] One Piece - 1080 (1080p) [ABCD1234].mkv", "One Piece", 0, 0, 1080, 0, "1080p", "", "", ""},
		{"Spider-Man.No.Way.Home.2021.2160p.WEB-DL.DDP5.1.Atmos.HDR.HEVC-CMRG", "Spider Man No Way Home", 2021, 0, 0, 0, "2160p", "WEB", "HEVC", "CMRG"},
		{"The.Matrix.1999.2160p.BluRay.REMUX.HEVC.DTS-HD.MA.TrueHD.7.1.Atmos-GROUP", "The Matrix", 1999, 0, 0, 0, "2160p", "BluRay", "HEVC", "GROUP"},
		{"Dune.Part.Two.2024.1080p.WEB-DL.DDP5.1.Atmos.H.264-FLUX", "Dune Part Two", 2024, 0, 0, 0, "1080p", "WEB", "h264", "FLUX"},
		{"PlainName", "PlainName", 0, 0, 0, 0, "", "", "", ""},
		{"pack/movie.mkv", "movie", 0, 0, 0, 0, "", "", "", ""},
	}
	for _, c := range cases {
		r := parseReleaseName(c.in)
		if r.Title != c.title || r.Year != c.year || r.Season != c.season || r.Episode != c.ep || r.Episode2 != c.ep2 ||
			r.Quality != c.quality || r.Source != c.source || r.Codec != c.codec || r.Group != c.group {
			t.Errorf("%q:\n got  title=%q year=%d s=%d e=%d e2=%d q=%q src=%q codec=%q group=%q\n want title=%q year=%d s=%d e=%d e2=%d q=%q src=%q codec=%q group=%q",
				c.in, r.Title, r.Year, r.Season, r.Episode, r.Episode2, r.Quality, r.Source, r.Codec, r.Group,
				c.title, c.year, c.season, c.ep, c.ep2, c.quality, c.source, c.codec, c.group)
		}
	}
}

// The search asks for the title and nothing else: no season, no episode, no quality, no group.
func TestParseReleaseNameSearchQuery(t *testing.T) {
	cases := map[string]string{
		"Reacher.S04E04.720p.x264-FENIX":                              "Reacher",
		"Clayface.2026.1080p.WEBRip.AAC5.1.HEVC.10bit-MRWHISKERS.mkv": "Clayface",
		"House.of.the.Dragon.S02E01.1080p.MAX.WEB-DL.H.264-FLUX":      "House of the Dragon",
	}
	for in, want := range cases {
		if got := parseReleaseName(in).Query(); got != want {
			t.Errorf("%q: query %q, want %q", in, got, want)
		}
	}
}

// An adult release has no movie title: the first token is the site, the numeric group is the date and
// the rest are the performers, so the fallback query is site plus performers.
func TestParseReleaseNameAdult(t *testing.T) {
	r := parseReleaseName("FilthyTaboo.26.11.27.Syren.De.Mer.And.Dee.Williams.XXX.480p.MP4-XXX[XC]")
	if !r.Adult {
		t.Fatal("not read as an adult release")
	}
	if r.Site != "FilthyTaboo" {
		t.Errorf("site %q", r.Site)
	}
	if r.Performers != "Syren De Mer And Dee Williams" {
		t.Errorf("performers %q", r.Performers)
	}
	if r.Date != "26.11.27" {
		t.Errorf("date %q", r.Date)
	}
	if r.Quality != "480p" {
		t.Errorf("quality %q", r.Quality)
	}
	if r.Season != 0 || r.Episode != 0 {
		t.Errorf("read as an episode: s=%d e=%d", r.Season, r.Episode)
	}
	if plain := parseReleaseName("Reacher.S04E04.720p.x264-FENIX"); plain.Adult {
		t.Error("a series release was read as adult")
	}
}

// A tracker's own name in front of a release is not part of the title. The user's case was a torrent
// named "TORRENTGALAXY Reacher S04E04", which used to be searched for as "TORRENTGALAXY Reacher" and
// matched nothing. A title word that merely looks like a site name stays.
func TestParseReleaseNameDropsLeadingSiteWord(t *testing.T) {
	for in, want := range map[string]string{
		"TORRENTGALAXY Reacher S04E04.720p.WEB.h264-GROUP": "Reacher",
		"1337x Reacher S01E01 1080p":                       "Reacher",
		"TorrentGalaxy Reacher S04E04":                     "Reacher",
		"[TGX] Reacher S04E04 1080p":                       "Reacher",
		"EZTv Reacher S04E04 HDTV":                         "Reacher",
		"INTERSTELLAR 2014 1080p BluRay x264-SPARKS":       "INTERSTELLAR",
		"YIFY": "YIFY",
	} {
		if got := parseReleaseName(in).Query(); got != want {
			t.Errorf("%q: title %q, want %q", in, got, want)
		}
	}
	r := parseReleaseName("TORRENTGALAXY Reacher S04E04.720p.WEB.h264-GROUP")
	if r.Season != 4 || r.Episode != 4 || r.Quality != "720p" {
		t.Fatalf("fields after the site word: %+v", r)
	}
}

// A season pack names its season with no episode ("...S03.Complete.720p..."). That S03 is the season and must not
// stay in the title: "Fear the Walking Dead S03" is a title no provider knows, and the automatic match dead-ended
// on it with "No match found".
func TestParseReleaseNameDropsASeasonPackMarker(t *testing.T) {
	cases := []struct {
		name, title string
		season      int
	}{
		{"Fear.the.Walking.Dead.S03.Complete.720p.HDTV.x264[L.c]", "Fear the Walking Dead", 3},
		{"Reacher.S04.Complete.1080p.WEBRip.10bit.DDPS.1.x265-NeoNoir", "Reacher", 4},
		{"Reacher.S04E04.720p.x264-FENiX", "Reacher", 4},
	}
	for _, c := range cases {
		r := parseReleaseName(c.name)
		if r.Title != c.title || r.Season != c.season {
			t.Fatalf("%q parsed to title %q season %d, want %q season %d", c.name, r.Title, r.Season, c.title, c.season)
		}
		if r.Query() != c.title {
			t.Fatalf("%q asks for %q", c.name, r.Query())
		}
	}
	if r := parseReleaseName("Reacher.S04E04.720p.x264-FENiX"); r.Episode != 4 {
		t.Fatalf("an episode name must keep its episode, got %d", r.Episode)
	}
}

// Messy real-world shapes: site brackets, quality/codec/group tails, bracketed episode,
// title words that look like tags, year-in-title, and adult site/performer order.
func TestParseReleaseNameMessyShapes(t *testing.T) {
	cases := []struct {
		in, title    string
		year, season int
		ep           int
		adult        bool
		site         string
	}{
		{"[www.example-tracker.com] Some.Movie.2023.1080p.WEB-DL.DDP5.1.H.264-GRP.mkv", "Some Movie", 2023, 0, 0, false, ""},
		{"Charlottes.Web.2006.720p.BluRay.x264-GRP", "Charlottes Web", 2006, 0, 0, false, ""},
		{"Blade.Runner.2049.2017.2160p.WEB-DL.HEVC-GRP", "Blade Runner 2049", 2017, 0, 0, false, ""},
		{"Final.Destination.Bloodlines.2025.1080p.WEBRip.x265-GRP", "Final Destination Bloodlines", 2025, 0, 0, false, ""},
		{"My.Show.[S01E01].1080p.WEB.h264-GRP", "My Show", 0, 1, 1, false, ""},
		{"xXx.2002.1080p.BluRay.x264-GRP", "xXx", 2002, 0, 0, false, ""},
		{"StudioName.25.01.15.Performer.One.And.Performer.Two.XXX.1080p.MP4-GRP", "StudioName Performer One And Performer Two", 0, 0, 0, true, "StudioName"},
		{"site.example.com - Scene Title Words XXX 720p", "Scene Title Words", 0, 0, 0, true, "site.example.com"},
	}
	for _, c := range cases {
		r := parseReleaseName(c.in)
		if r.Title != c.title || r.Year != c.year || r.Season != c.season || r.Episode != c.ep || r.Adult != c.adult || (c.site != "" && r.Site != c.site) {
			t.Errorf("%q: got title=%q year=%d s=%d e=%d adult=%v site=%q rest=%q", c.in, r.Title, r.Year, r.Season, r.Episode, r.Adult, r.Site, r.Rest)
		}
	}
	if r := parseReleaseName("StudioName.25.01.15.Performer.One.And.Performer.Two.XXX.1080p.MP4-GRP"); r.Date != "25.01.15" || r.Performers != "Performer One And Performer Two" {
		t.Errorf("adult fields: date=%q performers=%q", r.Date, r.Performers)
	}
}
