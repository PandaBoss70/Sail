package main

import (
	"testing"
)

func TestGrabberFileFilterSeparateFromExploration(t *testing.T) {
	f, e := newGrabberFilter("*.PDF, image*.jpg", "private*", 10, 100)
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		url         string
		size        int64
		known, want bool
	}{{"https://example.test/report.PDF", 10, true, true}, {"https://example.test/image01.jpg", 100, true, true}, {"https://example.test/private.pdf", 20, true, false}, {"https://example.test/report.pdf", 9, true, false}, {"https://example.test/report.pdf", 101, true, false}, {"https://example.test/report.pdf", 20, false, false}, {"https://example.test/page.html", 20, true, false}} {
		if got := f.accept(tc.url, tc.size, tc.known); got != tc.want {
			t.Fatal(tc, got)
		}
	}
	all, _ := newGrabberFilter("*", "", 0, 0)
	if !all.accept("https://example.test/page.html", 0, false) {
		t.Fatal("unbounded unknown excluded")
	}
}
func TestGrabberWildcardBoundedGrammar(t *testing.T) {
	for _, p := range []string{"*.pdf,", "a/b", "a?", "[ab]", "a\\b"} {
		if _, e := newGrabberFilter(p, "", 0, 0); e == nil {
			t.Fatal("invalid filter accepted", p)
		}
	}
	for _, tc := range []struct {
		p, v string
		want bool
	}{{"a*b*c", "axybzzc", true}, {"*.pdf", "file.pdf", true}, {"*.pdf", "file.pdf.exe", false}, {"*", "", true}, {"a**b", "ab", true}} {
		if grabberWildcard(tc.p, tc.v) != tc.want {
			t.Fatal(tc)
		}
	}
}

func TestGrabberFilterRefusesAmbiguousFilename(t *testing.T) {
	f, _ := newGrabberFilter("*", "*.exe", 0, 0)
	for _, raw := range []string{"https://example.test/run.exe;download", "https://example.test/run.exe%20", "https://example.test/run.exe%09", "https://example.test/run.exe/", "https://example.test/run.exe."} {
		if f.accept(raw, 10, true) {
			t.Fatal("filter ambiguity accepted", raw)
		}
	}
}
