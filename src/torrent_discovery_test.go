package main

import (
	"strings"
	"testing"
)

func TestMagnetNoPeerMessage(t *testing.T) {
	cases := []struct {
		name                           string
		answered, failed, seeds, nodes int
		known                          bool
		want                           string
	}{
		{"no tracker and no dht nodes", 0, 0, 0, 0, true, "no tracker and the DHT found no nodes"},
		{"no tracker, dht up", 0, 0, 0, 12, true, "no tracker and the DHT found no peers"},
		{"trackers silent, no dht nodes", 0, 3, 0, 0, true, "No tracker answered and the DHT found no nodes"},
		{"one tracker silent", 0, 1, 0, 40, true, "The magnet's tracker did not answer"},
		{"several trackers silent", 0, 3, 0, 40, true, "None of the magnet's 3 trackers answered"},
		{"trackers answer, no seeders", 2, 0, 0, 40, true, "report no seeders"},
		{"trackers answer with seeders", 2, 0, 615, 40, true, "report 615 seeder(s) but no peer connection"},
	}
	for _, c := range cases {
		got := magnetNoPeerMessage(c.answered, c.failed, c.seeds, c.nodes, c.known)
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want it to contain %q", c.name, got, c.want)
		}
		if strings.Contains(got, "%!") {
			t.Errorf("%s: message has a formatting fault: %q", c.name, got)
		}
	}
}

func TestAnnounceOutcomeCounts(t *testing.T) {
	var o announceOutcome
	o.record(true, 10)
	o.record(true, 5)
	o.record(false, 0)
	answered, failed, seeds := o.snapshot()
	if answered != 2 || failed != 1 || seeds != 15 {
		t.Fatalf("got answered %d failed %d seeds %d, want 2, 1, 15", answered, failed, seeds)
	}
}
