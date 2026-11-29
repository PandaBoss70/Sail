package main

import (
	"testing"
)

func TestGrabberScopeCanonicalAndExactOrigin(t *testing.T) {
	s, e := newGrabberScope("https://EXAMPLE.test:443/docs/index.html#start", 1, 10, 100)
	if e != nil || s.Start != "https://example.test/docs/index.html" || s.Directory != "/docs/" {
		t.Fatal(s, e)
	}
	v, e := s.resolve(s.Start, "child.html#part")
	if e != nil || v != "https://example.test/docs/child.html" {
		t.Fatal(v, e)
	}
	for _, ref := range []string{"https://sub.example.test/docs/f", "http://example.test/docs/f", "https://example.test:444/docs/f", "/other/f", "/docs2/f", "?token=private", "/docs/%2e%2e/private", "/docs/a%2fb", "/docs/%252e%252e/f", "/docs/a\\b"} {
		if _, e = s.resolve(s.Start, ref); e == nil {
			t.Fatal("unsafe link accepted", ref)
		}
	}
	if !s.exploreDepth(0) || !s.exploreDepth(1) || s.exploreDepth(2) {
		t.Fatal("wrong page depth")
	}
}
func TestGrabberScopeLimitsAndAmbiguity(t *testing.T) {
	for _, raw := range []string{"https://user:pass@example.test/f", "ftp://example.test/f", "https://example.test./f", "https://example.test/a//b", "https://example.test/a/../b", "https://example.test/f?", "https://example.test/f?q=1"} {
		if _, e := newGrabberScope(raw, 0, 1, 1); e == nil {
			t.Fatal("ambiguous source accepted", raw)
		}
	}
	if _, e := newGrabberScope("https://example.test/", 4, 50, 200); e == nil {
		t.Fatal("depth cap missing")
	}
}

func TestGrabberScopeEncodedBoundaryAndStrictInput(t *testing.T) {
	s, e := newGrabberScope("https://example.test/docs%20set/index.html", 0, 1, 1)
	if e != nil || s.Directory != "/docs%20set/" {
		t.Fatal(s, e)
	}
	if _, e = s.resolve(s.Start, "file.pdf"); e != nil {
		t.Fatal(e)
	}
	for _, raw := range []string{"https://exa_mple.test/f", "https://-example.test/f", "https://example..test/f", "https://example.test/%ff", "https://example.test/%1f/f", "https://example.test/%E2%80%AE/f"} {
		if _, e := newGrabberScope(raw, 0, 1, 1); e == nil {
			t.Fatal("unsafe start accepted")
		}
	}
	for _, ref := range []string{" file.pdf", "file.pdf ", string(make([]byte, 5000))} {
		if _, e = s.resolve(s.Start, ref); e == nil {
			t.Fatal("unsafe reference accepted")
		}
	}
}

func TestGrabberScopeRejectsLegacyNumericHost(t *testing.T) {
	for _, raw := range []string{"http://127.1/f", "http://0x7f.1/f", "http://2130706433/f", "http://0x7f000001/f", "http://0177.0.0.1/f"} {
		if _, e := newGrabberScope(raw, 0, 1, 1); e == nil {
			t.Fatal("legacy numeric host accepted", raw)
		}
	}
}
