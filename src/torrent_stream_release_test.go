package main

import "testing"

// A stream-only torrent is marked closed only when the player actually played, because that flag is what raises
// the Keep or delete question in the window. A player that exited without showing anything must not ask him what
// to do with a download that never played.
func TestStreamReleasedOnlyClosesAfterPlayback(t *testing.T) {
	e := &torrentEngine{streams: map[string]*torrentStreamState{"h1": {File: 0, Temp: true}}}
	e.StreamReleased("h1", false)
	if st := e.streams["h1"]; st == nil || st.Closed {
		t.Fatalf("a stream that never played must not be marked closed: %+v", st)
	}
	e.StreamReleased("h1", true)
	if st := e.streams["h1"]; st == nil || !st.Closed {
		t.Fatal("a stream that played must be marked closed so the question is asked")
	}
	// A normal download's stream state is dropped either way: it has no question of its own.
	e.streams["h2"] = &torrentStreamState{File: 1}
	e.StreamReleased("h2", false)
	if _, ok := e.streams["h2"]; ok {
		t.Fatal("a normal download's stream state must be dropped")
	}
}
