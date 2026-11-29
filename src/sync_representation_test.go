package main

import (
	"mime"
	"net/http"
	"testing"
)

func TestSyncRepresentationReviewNotHTMLBan(t *testing.T) {
	h := http.Header{"Content-Type": []string{"text/html; charset=utf-8"}, "Content-Disposition": []string{`attachment; filename="report.html"`}}
	html, e := syncRepresentation(h)
	if e != nil || html.MediaType != "text/html" || html.Filename != "report.html" {
		t.Fatal(html, e)
	}
	if e = compareSyncRepresentation(html, html); e != nil {
		t.Fatal(e)
	}
	if e = compareSyncRepresentation(sailSyncRepresentation{MediaType: "application/pdf", Filename: "report.pdf"}, html); e == nil {
		t.Fatal("landing page accepted")
	}
	if e = compareSyncRepresentation(html, sailSyncRepresentation{MediaType: "text/html"}); e == nil {
		t.Fatal("filename removal ignored")
	}
	for _, cd := range []string{`attachment; filename="../report.pdf"`, `attachment; filename="a/b"`, `attachment; filename=".."`, `attachment; filename="a"; filename="b"`} {
		h.Set("Content-Disposition", cd)
		if _, e = syncRepresentation(h); e == nil {
			t.Fatal("unsafe metadata accepted")
		}
	}
}

func TestSyncRepresentationAmbiguityAndDisposition(t *testing.T) {
	for _, h := range []http.Header{{"Content-Type": []string{"application/pdf", "text/html"}}, {"Content-Disposition": []string{"inline", "attachment"}}, {"Content-Type": []string{"text/html"}, "content-type": []string{"text/html"}}} {
		if _, e := syncRepresentation(h); e == nil {
			t.Fatal("duplicate accepted")
		}
	}
	a, _ := syncRepresentation(http.Header{"Content-Disposition": []string{`attachment; filename="a.bin"`}})
	b, _ := syncRepresentation(http.Header{"Content-Disposition": []string{`inline; filename="a.bin"`}})
	if compareSyncRepresentation(a, b) == nil {
		t.Fatal("disposition ignored")
	}
	for _, name := range []string{"a.txt:stream", "CON.txt", "x. ", "a\x1fb", "a\u202eb"} {
		h := http.Header{}
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		if _, e := syncRepresentation(h); e == nil {
			t.Fatal("unsafe name accepted")
		}
	}
}

func TestSyncRepresentationPreservesJoiners(t *testing.T) {
	for _, name := range []string{"نامه\u200cها.pdf", "क्\u200dष.pdf", "👩\u200d💻.png"} {
		h := http.Header{}
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		v, e := syncRepresentation(h)
		if e != nil || v.Filename != name {
			t.Fatal("joiner rejected", v, e)
		}
	}
}
