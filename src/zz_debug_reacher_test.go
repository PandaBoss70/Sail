package main

import (
	"fmt"
	"testing"
)

func TestDebugReacherParse(t *testing.T) {
	for _, name := range []string{
		"Reacher.S02E04.WEB.x264-TORRENTGALAXY[TGx]",
		"Reacher.S02E04.1080p.WEB.h264-ETHEL",
		"Reacher.S02E04.WEB.x264-TORRENTGALAXY",
		"Reacher.S02E04.WEB.x264-TORRENTGALAXY[TGx].mkv",
	} {
		r := parseReleaseName(name)
		fmt.Printf("NAME   %q\n  title=%q year=%d season=%d episode=%d quality=%q source=%q codec=%q group=%q adult=%v site=%q\n  Query()=%q IsSeries=%v\n",
			name, r.Title, r.Year, r.Season, r.Episode, r.Quality, r.Source, r.Codec, r.Group, r.Adult, r.Site, r.Query(), r.IsSeries())
		n := normalizeRelease(name)
		fmt.Printf("  normalize=%q\n", n)
	}
}
