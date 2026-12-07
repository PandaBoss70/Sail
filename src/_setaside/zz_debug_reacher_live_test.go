package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// Live check of the exact release name the user reported, through the real 1.7 search and fetch path.
func TestDebugReacherLookup(t *testing.T) {
	name := "Reacher.S02E04.WEB.x264-TORRENTGALAXY[TGx]"
	rel := parseReleaseName(name)
	fmt.Printf("parse: title=%q year=%d season=%d episode=%d\n", rel.Title, rel.Year, rel.Season, rel.Episode)
	providers := metaProviders(metaKeys{}, false)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	cands, answered, asked, _ := metaSearch(ctx, providers, name, rel.Title, rel.Year, false)
	cancel()
	fmt.Printf("search: answered=%d asked=%d candidates=%d\n", answered, asked, len(cands))
	for i, c := range cands {
		if i > 7 {
			break
		}
		fmt.Printf("  cand %d: source=%s title=%q year=%s kind=%s score=%d id=%s\n", i, c.Source, c.Title, c.Year, c.Kind, c.score, c.ID)
	}
	if len(cands) == 0 {
		return
	}
	fctx, fcancel := context.WithTimeout(context.Background(), 25*time.Second)
	m, picked, err := metaFetchAny(fctx, providers, cands, false)
	fcancel()
	fmt.Printf("fetch: err=%v picked=%q\n", err, picked.Title)
	if m != nil {
		fmt.Printf("  meta title=%q year=%q kind=%s poster=%v background=%v episodes=%d sources=%v\n",
			m.Title, m.Year, m.Kind, m.Poster != "", m.Background != "", len(m.Episodes), m.Sources)
	}
}
