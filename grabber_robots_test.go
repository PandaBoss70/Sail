package main

import (
	"testing"
)

func TestGrabberRobotsConservativePolicy(t *testing.T) {
	r, e := parseGrabberRobots([]byte("User-agent: *\nDisallow: /private\nAllow: /private/public\nDisallow: /same\nAllow: /same\n"))
	if e != nil {
		t.Fatal(e)
	}
	r.origin = "https://example.test"
	for _, tc := range []struct {
		url  string
		want bool
	}{{"https://example.test/private/f", false}, {"https://example.test/private/public/f", true}, {"https://example.test/other", true}, {"https://example.test/same", true}, {"https://example.test/%70rivate", false}} {
		if r.allows(tc.url) != tc.want {
			t.Fatal(tc)
		}
	}
	for _, raw := range []string{"User-agent: OtherBot\nDisallow: /", "User-agent: *\nDisallow: /*.zip$", "User-agent: *\nCrawl-delay: 10", "User-agent: *\nSitemap: https://example.test/map", "Disallow: /private", "User-agent: *\nDisallow: /%70rivate"} {
		if _, e := parseGrabberRobots([]byte(raw)); e == nil {
			t.Fatal("unsupported policy silently ignored")
		}
	}
}

func TestGrabberRobotsInvalidAndUnboundDeny(t *testing.T) {
	r, e := parseGrabberRobots([]byte("User-agent: named\nDisallow: /"))
	if e == nil || r.allows("https://example.test/f") {
		t.Fatal("parse failure allows")
	}
	r, e = parseGrabberRobots([]byte("User-agent: *\nAllow: /"))
	if e != nil || r.allows("https://example.test/f") {
		t.Fatal("unbound allows")
	}
	r.origin = "https://example.test"
	if !r.allows("https://example.test/f") || r.allows("https://other.test/f") {
		t.Fatal("origin not bound")
	}
}
