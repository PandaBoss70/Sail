package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A stall is ten seconds without growth, reported once, then quiet for two minutes, and never while paused.
func TestStallWatchFiresOnce(t *testing.T) {
	w := newStallWatch()
	now := time.Now()
	// Data flowing: nothing fires, and the counter stays at zero.
	for i := 0; i < 20; i++ {
		secs, fire := w.sample(int64(i)*1024, false, now.Add(time.Duration(i)*time.Second))
		if fire || secs != 0 {
			t.Fatalf("growing file fired at sample %d: secs=%d fire=%v", i, secs, fire)
		}
	}
	// Growth stops at 19 KB.
	base := int64(19 * 1024)
	var fires int
	var firstSecs int
	for i := 1; i <= 60; i++ {
		secs, fire := w.sample(base, false, now.Add(time.Duration(i)*time.Second))
		if fire {
			fires++
			if fires == 1 {
				firstSecs = secs
			}
		}
		if i < 10 && fire {
			t.Fatalf("fired after only %d seconds without growth", i)
		}
	}
	if fires != 1 {
		t.Fatalf("one stall should give one line, got %d", fires)
	}
	if firstSecs != 10 {
		t.Fatalf("first line should come at 10 seconds, came at %d", firstSecs)
	}
	// Growth resumes, then stops again: a new stall is a new line.
	w.sample(base+4096, false, now.Add(100*time.Second))
	var second bool
	for i := 1; i <= 12; i++ {
		if _, fire := w.sample(base+4096, false, now.Add(time.Duration(100+i)*time.Second)); fire {
			second = true
		}
	}
	if !second {
		t.Fatal("a second stall after new data wrote nothing")
	}
}

// A paused player downloads nothing on purpose, so it must never be reported as a stall.
func TestStallWatchPaused(t *testing.T) {
	w := newStallWatch()
	now := time.Now()
	w.sample(1000, false, now)
	for i := 1; i <= 120; i++ {
		if _, fire := w.sample(1000, true, now.Add(time.Duration(i)*time.Second)); fire {
			t.Fatalf("fired while paused at second %d", i)
		}
	}
	// Playing again with no growth: the count starts from that moment, so the line still comes.
	fired := 0
	for i := 1; i <= 15; i++ {
		if _, fire := w.sample(1000, false, now.Add(time.Duration(200+i)*time.Second)); fire {
			fired++
		}
	}
	if fired != 1 {
		t.Fatalf("resuming playback without data should give one line, got %d", fired)
	}
}

// The line has to carry every fact the user asked for, in a form that can be read back later.
func TestStallLineContent(t *testing.T) {
	f := stallFacts{
		Seconds: 14, State: "downloading", File: 2, FileName: "Dune.2021.1080p.mkv", DonePct: 18.42,
		Peers: 3, Active: 1, Seeds: 0, Total: 47, DHT: "on 0.0.0.0:42069",
		Trackers: []string{"udp://tracker.example:1337: ok seeds=12 leechers=40", "http://t.example/announce: error timed out (context deadline exceeded)"},
	}
	line := f.Line()
	for _, want := range []string{"stream stalled 14s", "state=downloading", "file=2", "Dune.2021.1080p.mkv",
		"done=18.4%", "peers=3", "seeds=0", "known 47", "dht=on 0.0.0.0:42069", "udp://tracker.example:1337", "http://t.example/announce"} {
		if !strings.Contains(line, want) {
			t.Errorf("line is missing %q:\n%s", want, line)
		}
	}
	empty := stallFacts{Seconds: 11, State: "metadata", File: 0}
	if got := empty.Line(); !strings.Contains(got, "trackers=none") {
		t.Errorf("a torrent without trackers should say so:\n%s", got)
	}
	rows := []torrentTrackerInfo{
		{URL: "udp://a", OK: true, Seeds: 5, Leechers: 9},
		{URL: "udp://b", OK: false, Message: "timed out", Detail: "context deadline exceeded"},
		{URL: "udp://c"},
	}
	got := []string{trackerProbeLine(rows[0]), trackerProbeLine(rows[1]), trackerProbeLine(rows[2])}
	if !strings.Contains(got[0], "ok seeds=5 leechers=9") || !strings.Contains(got[1], "error timed out") || !strings.Contains(got[2], "no answer yet") {
		t.Errorf("tracker rows read wrong: %v", got)
	}
}

// The pause state the skin writes is what the watchdog reads.
func TestPlayerPaused(t *testing.T) {
	dir := t.TempDir()
	if playerPaused(dir) {
		t.Fatal("a missing state file must count as playing")
	}
	if err := os.WriteFile(playerStatePath(dir), []byte(`{"paused":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !playerPaused(dir) {
		t.Fatal("paused player not seen")
	}
	if err := os.WriteFile(playerStatePath(dir), []byte(`{"paused":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if playerPaused(dir) {
		t.Fatal("playing player seen as paused")
	}
	if err := os.WriteFile(filepath.Join(dir, "sail-player-state.json"), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if playerPaused(dir) {
		t.Fatal("unreadable state must count as playing")
	}
}
