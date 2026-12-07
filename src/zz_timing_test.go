package main

import (
	"context"
	"testing"
	"time"
)

func TestZZTimingColdLookup(t *testing.T) {
	dir := t.TempDir()
	providers := metaProviders(loadMetaKeys(dir), false)
	raw := "Clayface.2026.1080p.WEBRip.AAC5.1.HEVC.10bit-MRWHISKERS.mkv"
	started := time.Now()
	cands, answered, asked, _ := metaSearch(context.Background(), providers, raw, "Clayface 2026 1080p WEBRip", 0, false)
	t.Logf("TIMING cold lookup %d ms, %d of %d providers answered, %d candidates", time.Since(started).Milliseconds(), answered, asked, len(cands))
}
