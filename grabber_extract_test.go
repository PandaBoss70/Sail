package main

import (
	"strings"
	"testing"
)

func TestGrabberHTMLTokenizerNoExecutionAndBounds(t *testing.T) {
	s, _ := newGrabberScope("https://example.test/docs/index.html", 1, 10, 20)
	body := `<html><base href="/docs/sub/"><a href="page.html#part">page</a><img src="image.png"><script>let x='<a href="evil.html">';</script><form action="submit"><input src="x"></form><a href="https://other.test/file">external</a><a href="file?secret=x">query</a><a href="page.html">duplicate</a><source src="sound.mp3"></html>`
	links, e := extractGrabberLinks(s, s.Start, []byte(body))
	if e != nil || len(links) != 3 || links[0].URL != "https://example.test/docs/sub/page.html" || links[0].Kind != "unclassified-link" || links[1].Kind != "asset" {
		t.Fatal(links, e)
	}
	for _, bad := range []string{`<base href="https://other.test/"><a href="file">`, `<base href="/docs/"><base href="/docs/sub/">`, strings.Repeat("x", 1<<20+1)} {
		if _, e = extractGrabberLinks(s, s.Start, []byte(bad)); e == nil {
			t.Fatal("ambiguous/oversize HTML accepted", bad[:min(len(bad), 100)])
		}
	}
}
func TestGrabberDepthZeroStillExtractsAssets(t *testing.T) {
	s, _ := newGrabberScope("https://example.test/", 0, 1, 1)
	v, e := extractGrabberLinks(s, s.Start, []byte(`<img src="a.png">`))
	if e != nil || len(v) != 1 {
		t.Fatal(v, e)
	}
	if _, e = extractGrabberLinks(s, s.Start, []byte(`<img src="a.png"><img src="b.png">`)); e == nil {
		t.Fatal("candidate cap ignored")
	}
}

func TestGrabberHTMLDuplicateUsesTokenizerFirstAttribute(t *testing.T) {
	s, _ := newGrabberScope("https://example.test/", 0, 1, 10)
	v, e := extractGrabberLinks(s, s.Start, []byte(`<a href="first" href="second">`))
	if e != nil || len(v) != 1 || v[0].URL != "https://example.test/first" {
		t.Fatal(v, e)
	}
}

func TestGrabberLateBaseAppliesToAllLinks(t *testing.T) {
	s, _ := newGrabberScope("https://example.test/docs/index.html", 0, 1, 10)
	v, e := extractGrabberLinks(s, s.Start, []byte(`<a href="file.zip">before</a><base href="/docs/sub/"><img src="pic.png">`))
	if e != nil || len(v) != 2 || v[0].URL != "https://example.test/docs/sub/file.zip" {
		t.Fatal(v, e)
	}
}

func TestGrabberHTMLCharsetRequiresExplicitSupportedEncoding(t *testing.T) {
	s, _ := newGrabberScope("https://example.test/", 0, 1, 10)
	for _, body := range []string{`<meta charset="windows-1252"><a href="f">`, `<meta http-equiv="Content-Type" content="text/html; charset=shift_jis"><a href="f">`} {
		if _, e := extractGrabberLinks(s, s.Start, []byte(body)); e == nil {
			t.Fatal("unsupported charset silently parsed")
		}
	}
	if _, e := extractGrabberLinks(s, s.Start, []byte(`<meta charset="utf-8"><a href="f">`)); e != nil {
		t.Fatal(e)
	}
}

func TestGrabberRejectsNULAndReplacementTarget(t *testing.T) {
	s, _ := newGrabberScope("https://example.test/", 0, 1, 10)
	if _, e := extractGrabberLinks(s, s.Start, []byte("<a href='x\x00y'>")); e == nil {
		t.Fatal("NUL parsed into target")
	}
	v, e := extractGrabberLinks(s, s.Start, []byte(`<a href="x&#0;y">`))
	if e != nil || len(v) != 0 {
		t.Fatal(v, e)
	}
}

func TestGrabberCandidateCapPreservesEligiblePrefix(t *testing.T) {
	s, _ := newGrabberScope("https://example.test/", 0, 1, 1)
	v, e := extractGrabberLinks(s, s.Start, []byte(`<img src="a.png"><img src="b.png">`))
	if e != errGrabberCandidateCap || len(v) != 1 {
		t.Fatal(v, e)
	}
	body := strings.Repeat(`<a href="mailto:a@example.test">x</a>`, 2100) + `<meta charset="uTf8"><img src="a.png">`
	v, e = extractGrabberLinks(s, s.Start, []byte(body))
	if e != nil || len(v) != 1 {
		t.Fatal("irrelevant links exhausted candidate workload", e, len(v))
	}
}

func TestGrabberFinalBaseRescuesRelativeLink(t *testing.T) {
	s, _ := newGrabberScope("https://example.test/docs/a/index.html", 1, 5, 5)
	for _, body := range []string{`<base href="/docs/a/sub/"><a href="../x.zip">`, `<a href="../x.zip"><base href="/docs/a/sub/">`} {
		links, e := extractGrabberLinks(s, s.Start, []byte(body))
		if e != nil || len(links) != 1 || links[0].URL != "https://example.test/docs/a/x.zip" {
			t.Fatal(links, e)
		}
	}
	links, e := extractGrabberLinks(s, s.Start, []byte(`<a href="../x.zip">`))
	if e != nil || len(links) != 0 {
		t.Fatal(links, e)
	}
}
