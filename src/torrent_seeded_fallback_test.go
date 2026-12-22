package main

import (
	"testing"
	"time"
)

// A pack's next playable video is the next video file in the torrent's own order; a subtitle, a text file or the
// end of the list is not a candidate.
func TestNextPlayableVideoSkipsEverythingButVideo(t *testing.T) {
	names := []string{"Reacher.S04E01.mkv", "Reacher.S04E02.nfo", "Reacher.S04E02.srt", "Reacher.S04E02.mkv"}
	if next, ok := nextPlayableVideo(names, 0); !ok || next != 3 {
		t.Fatalf("next after the first episode: %d %v", next, ok)
	}
	if _, ok := nextPlayableVideo(names, 3); ok {
		t.Fatal("the last video has no next")
	}
	if next, ok := nextPlayableVideo(names, -1); !ok || next != 0 {
		t.Fatalf("from before the first file: %d %v", next, ok)
	}
}

// A torrent with one video keeps the behaviour it had: no first-byte window is waited out, so a single-file
// stream opens exactly as before.
func TestNextSeededVideoDoesNotWaitForASingleVideoTorrent(t *testing.T) {
	e, hash, idx, _, _ := streamSwarm(t)
	began := time.Now()
	if got, ok := e.nextSeededVideo(hash, idx, 5*time.Second); got != idx || !ok {
		t.Fatalf("file %d, want %d", got, idx)
	}
	if waited := time.Since(began); waited > time.Second {
		t.Fatalf("a single-video torrent waited %s for a window it does not need", waited)
	}
}

// The window runs once per file: the player opens several requests for the same file, and each of them must not
// wait it out again.
func TestProbeStreamOnceRunsOncePerFile(t *testing.T) {
	e, hash, idx, _, _ := streamSwarm(t)
	// The handler always runs with a stream state for this torrent; the window is remembered on it.
	e.mu.Lock()
	if e.streams == nil {
		e.streams = map[string]*torrentStreamState{}
	}
	e.streams[hash] = &torrentStreamState{File: idx}
	e.mu.Unlock()
	if got, ok := e.probeStreamOnce(hash, idx, time.Second); got != idx || !ok {
		t.Fatalf("first probe returned %d", got)
	}
	e.mu.Lock()
	probed := e.streams[hash] != nil && e.streams[hash].Probed
	e.mu.Unlock()
	if !probed {
		t.Fatal("the window must be remembered for this file")
	}
	began := time.Now()
	if got, ok := e.probeStreamOnce(hash, idx, 5*time.Second); got != idx || !ok {
		t.Fatalf("second probe returned %d", got)
	}
	if waited := time.Since(began); waited > time.Second {
		t.Fatalf("the second request waited %s", waited)
	}
}
