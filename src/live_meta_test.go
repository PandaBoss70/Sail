package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestLiveMetaNames runs the real parser and the real keyless providers over a list of release names and prints
// what each one found. Skipped unless SAIL_LIVE_META=1.
func TestLiveMetaNames(t *testing.T) {
	if os.Getenv("SAIL_LIVE_META") == "" {
		t.Skip("set SAIL_LIVE_META=1")
	}
	names := strings.Split(strings.TrimSpace(os.Getenv("SAIL_LIVE_NAMES")), "\n")
	provs := metaProviders(metaKeys{}, false)
	var wg sync.WaitGroup
	res := make([]string, len(names))
	for i, n := range names {
		wg.Add(1)
		go func(i int, n string) {
			defer wg.Done()
			rel := parseReleaseName(n)
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			cs, ans, asked, _ := metaSearch(ctx, provs, n, rel.Title, rel.Year, false)
			cancel()
			best := "-"
			if len(cs) > 0 {
				best = cs[0].Source + ": " + cs[0].Title + " (" + cs[0].Year + ")"
			}
			res[i] = fmt.Sprintf("%-66s q=%q y=%d s=%d e=%d | %d/%d | %s", n, rel.Title, rel.Year, rel.Season, rel.Episode, ans, asked, best)
		}(i, n)
	}
	wg.Wait()
	for _, r := range res {
		t.Log(r)
	}
}
