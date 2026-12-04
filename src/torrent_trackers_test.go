package main

import (
	"testing"
)

func TestValidTrackerURL(t *testing.T) {
	for _, u := range []string{"http://t.example/announce", "https://t.example:443/a", "udp://t.example:1337/announce"} {
		if !validTrackerURL(u) {
			t.Fatal("rejected", u)
		}
	}
	for _, u := range []string{"", "ftp://x/a", "javascript:alert(1)", "http://", "t.example"} {
		if validTrackerURL(u) {
			t.Fatal("accepted", u)
		}
	}
}

func TestFetchTrackerListRejectsNonHTTPS(t *testing.T) {
	if _, err := fetchTrackerList("http://example.invalid/list.txt"); err == nil {
		t.Fatal("plain http accepted")
	}
	if v, err := fetchTrackerList("  "); err != nil || v != nil {
		t.Fatal("empty must be off")
	}
}

func TestSetTrackersAddRemove(t *testing.T) {
	e := &torrentEngine{dir: t.TempDir(), local: true}
	h, err := e.AddMagnet("magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&tr=http%3A%2F%2Fa.example%2Fannounce")
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err := e.SetTrackers(h, []string{"http://b.example/announce", "udp://c.example:1/announce"}); err != nil {
		t.Fatal(err)
	}
	got := trackerList(e.find(h))
	if len(got) != 2 || got[0] != "http://b.example/announce" {
		t.Fatalf("got %v", got)
	}
	if err := e.SetTrackers(h, []string{"nonsense"}); err == nil {
		t.Fatal("invalid accepted")
	}
	if err := e.SetTrackers(h, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(trackerList(e.find(h))); n != 0 {
		t.Fatalf("remove all left %d", n)
	}
}
