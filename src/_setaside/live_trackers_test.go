package main

import (
	"os"
	"testing"
	"time"
)

// TestLiveTrackerCandidates asks a list of public trackers about one well-seeded torrent and prints what each
// answered. Skipped unless SAIL_LIVE_TRACKERS=1.
var extraCandidates = []string{
	"https://tracker.lelux.fi:443/announce",
	"https://tracker.nyaa.uk:443/announce",
	"https://tracker.srv00.com:443/announce",
	"https://tr.nyacat.pw:443/announce",
	"https://tracker.dhitechnical.com:443/announce",
	"https://tracker.army:443/announce",
	"https://tracker.qu.ax:443/announce",
	"http://tracker.army:80/announce",
	"https://open.tracker.cl:443/announce",
	"http://tracker.torrent.eu.org:80/announce",
}

func TestLiveTrackerCandidates(t *testing.T) {
	if os.Getenv("SAIL_LIVE_TRACKERS") == "" {
		t.Skip("set SAIL_LIVE_TRACKERS=1 to run the live tracker check")
	}
	var ih [20]byte
	for i, b := range []byte{0xe7, 0x5a, 0x1a, 0x6b, 0x92, 0x28, 0x15, 0xd6, 0x4c, 0xfa, 0x9b, 0x89, 0x04, 0x20, 0x8d, 0x3a, 0x85, 0x14, 0x34, 0x95} {
		ih[i] = b
	}
	for _, u := range append(fallbackTrackers(), extraCandidates...) {
		seeds, leechers, took, err := announceOnce(u, ih, 0, 6881)
		if err != nil {
			t.Logf("FAIL %-60s %6dms %v", u, took.Milliseconds(), friendlyTrackerErr(err))
			continue
		}
		t.Logf("OK   %-60s %6dms seeds %d leechers %d", u, took.Milliseconds(), seeds, leechers)
	}
	_ = time.Second
}
