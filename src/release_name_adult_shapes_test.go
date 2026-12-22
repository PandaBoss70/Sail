package main

import "testing"

// Adult file names put the site or studio in front of the title, carry junk in front of it, and keep
// abbreviations inside it. These tests are built from those shapes with neutral placeholder words; the
// ordinary parser tests next to them cover movie and series names.

// A site or studio prefix in front of the title, in each of the three shapes it is written in.
func TestAdultNamingSitePrefix(t *testing.T) {
	cases := []struct {
		in     string
		site   string
		title  string
		year   int
		adult  bool
		scene  bool
		series bool
	}{
		{"[Studio] Title 1080p", "Studio", "Title", 0, false, false, false},
		{"Studio - Title (2022) 720p", "Studio", "Title", 2022, false, false, false},
		{"Site.com.Title.2022.1080p", "Site.com", "Title", 2022, true, false, false},
		{"Site.com.Title.S02E03.1080p", "Site.com", "Title", 0, true, false, true},
	}
	for _, c := range cases {
		r := parseReleaseName(c.in)
		if r.Site != c.site || r.Title != c.title || r.Year != c.year || r.Adult != c.adult || r.Scene != c.scene || r.IsSeries() != c.series {
			t.Errorf("%q:\n got  site=%q title=%q year=%d adult=%v scene=%v series=%v\n want site=%q title=%q year=%d adult=%v scene=%v series=%v",
				c.in, r.Site, r.Title, r.Year, r.Adult, r.Scene, r.IsSeries(),
				c.site, c.title, c.year, c.adult, c.scene, c.series)
		}
	}
}

// Junk in front of the title: a quality or codec token where it does not belong, a bracketed site tag, a
// noise word. The title in the middle is still the title.
func TestAdultNamingLeadingJunk(t *testing.T) {
	cases := []struct{ in, title string }{
		{"1080p.Title.2022.720p.x264", "Title"},
		{"[Site] Title.2022.1080p", "Title"},
		{"PROPER.Title.2022.1080p", "Title"},
	}
	for _, c := range cases {
		if got := parseReleaseName(c.in).Title; got != c.title {
			t.Errorf("%q: title %q, want %q", c.in, got, c.title)
		}
	}
}

// Abbreviations inside the title stay inside it: a short all-caps word is not a release group, and dotted
// initials stay part of the name instead of becoming a codec or a group.
func TestAdultNamingAbbreviations(t *testing.T) {
	cases := []struct{ in, title string }{
		{"Studio - Title BB (2022) 1080p", "Title BB"},
		{"Title-BB.2022.1080p", "Title BB"},
		{"J.R.Smith.2022.1080p", "J R Smith"},
		{"Studio - Title BB 1080p", "Title BB"},
	}
	for _, c := range cases {
		r := parseReleaseName(c.in)
		if r.Title != c.title {
			t.Errorf("%q: title %q, want %q", c.in, r.Title, c.title)
		}
		if r.Group != "" {
			t.Errorf("%q: %q was taken as the release group", c.in, r.Group)
		}
		if r.Codec != "" {
			t.Errorf("%q: %q was taken as the codec", c.in, r.Codec)
		}
	}
}

// A year or an episode marker in the middle of the name, not only at the end.
func TestAdultNamingMiddleYearAndEpisode(t *testing.T) {
	r := parseReleaseName("Studio - Title 2022 1080p WEB-DL")
	if r.Title != "Title" || r.Year != 2022 || r.Quality != "1080p" {
		t.Errorf("middle year: title=%q year=%d quality=%q", r.Title, r.Year, r.Quality)
	}
	r = parseReleaseName("Site.com.Title.2022.S02E03.1080p")
	if r.Site != "Site.com" || r.Title != "Title" || r.Season != 2 || r.Episode != 3 || r.Year != 2022 {
		t.Errorf("middle episode: site=%q title=%q s=%d e=%d year=%d", r.Site, r.Title, r.Season, r.Episode, r.Year)
	}
}

// The two marks: a site with a release date and a cast is a scene release, a site in front of a real title
// is a studio-style adult release, and an ordinary movie or series is neither.
func TestAdultNamingMarks(t *testing.T) {
	scene := parseReleaseName("Site.26.11.27.Name.One.And.Name.Two.XXX.480p.MP4-XXX")
	if !scene.Adult || !scene.Scene {
		t.Fatalf("scene release: adult=%v scene=%v", scene.Adult, scene.Scene)
	}
	if scene.Site != "Site" || scene.Date != "26.11.27" {
		t.Fatalf("scene release: site=%q date=%q", scene.Site, scene.Date)
	}
	if scene.Performers != "Name One And Name Two" {
		t.Fatalf("scene release: performers %q", scene.Performers)
	}
	studio := parseReleaseName("Site.com.Title.1080p")
	if !studio.Adult || studio.Scene {
		t.Fatalf("studio release: adult=%v scene=%v", studio.Adult, studio.Scene)
	}
	if studio.Performers != "" {
		t.Fatalf("a studio release has no cast line: %q", studio.Performers)
	}
	plain := parseReleaseName("Reacher.S04E04.720p.x264-FENIX")
	if plain.Adult || plain.Scene || plain.Site != "" {
		t.Fatalf("ordinary series read as adult: adult=%v scene=%v site=%q", plain.Adult, plain.Scene, plain.Site)
	}
	// A bracketed uploader group on a series release is not a site, and a bare bracketed or dashed prefix
	// never marks a release adult on its own.
	if got := parseReleaseName("[Uploader] Some Show S01E02 1080p"); got.Site != "" || got.Adult {
		t.Fatalf("uploader group read as a site: site=%q adult=%v", got.Site, got.Adult)
	}
	if got := parseReleaseName("[Studio] Title 1080p"); got.Adult {
		t.Fatalf("a bare bracketed prefix marked the release adult")
	}
}
