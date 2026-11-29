package main

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestURLTextReviewAndExactBytes(t *testing.T) {
	raw := "https://example.test/a%20b?X=a%2Fb+Q&v=1#frag"
	input := "\ufefffirst <" + raw + ">\r\nsecond https://[2001:db8::1]:8443/ملف\nagain " + raw + "\nbad https://user:secret@example.test/f\nword abchttps://bad.test/no\nfile:///not-accepted"
	r, e := ParseURLText(context.Background(), input, URLTextLimits{})
	if e != nil {
		t.Fatal(e)
	}
	if len(r.URLs) != 2 || r.URLs[0] != raw || len(r.Duplicates) != 1 || len(r.Rejected) != 1 || r.Rejected[0].Line != 4 || r.Occurrences != 4 {
		t.Fatalf("%+v", r)
	}
	if r.Rejected[0].Reason == "" {
		t.Fatal("no review reason")
	}
}
func TestURLTextRoundtripAndNoSilentRewrites(t *testing.T) {
	urls := []string{"https://example.test/it's.zip?x=1&y=2", "https://example.test/../a%2Fb?signature=b+a%3D", "http://例子.测试/ملف#frag"}
	out, e := ExportURLText(context.Background(), urls, URLTextLimits{})
	if e != nil {
		t.Fatal(e)
	}
	got, e := ParseURLText(context.Background(), out, URLTextLimits{})
	if e != nil || !reflect.DeepEqual(got.URLs, urls) {
		t.Fatal(out, got, e)
	}
	r, e := ParseURLText(context.Background(), "Link https://example.test/file.zip.", URLTextLimits{})
	if e != nil || r.URLs[0] != "https://example.test/file.zip." {
		t.Fatal("punctuation silently stripped", r, e)
	}
	// Exact duplicate policy deliberately does not equate different signed URLs.
	r, e = ParseURLText(context.Background(), "https://example.test/a?a=1&b=2\nhttps://example.test/a?b=2&a=1", URLTextLimits{})
	if e != nil || len(r.URLs) != 2 {
		t.Fatal(r, e)
	}
}
func TestURLTextBoundsAndEncodingAreAtomic(t *testing.T) {
	cases := []struct {
		text   string
		limits URLTextLimits
	}{{"https://example.test/a\nhttps://example.test/b", URLTextLimits{MaxURLs: 1}}, {"https://example.test/a\nhttps://example.test/a", URLTextLimits{MaxURLs: 1}}, {"ok\x00https://example.test/a", URLTextLimits{}}, {string([]byte{0xff}), URLTextLimits{}}, {"https://example.test/a", URLTextLimits{MaxBytes: 2}}, {"", URLTextLimits{MaxBytes: -1}}, {"", URLTextLimits{MaxURLs: 1001}}}
	for _, c := range cases {
		r, e := ParseURLText(context.Background(), c.text, c.limits)
		if e == nil || len(r.URLs) != 0 || r.Occurrences != 0 {
			t.Fatal(c, r, e)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r, e := ParseURLText(ctx, "https://example.test/a", URLTextLimits{}); e != context.Canceled || len(r.URLs) != 0 {
		t.Fatal(r, e)
	}
	if _, e := ParseURLText(nil, "", URLTextLimits{}); e == nil {
		t.Fatal("nil context accepted")
	}
}
func TestURLTextExportAtomicAndDuplicateOrder(t *testing.T) {
	urls := []string{"https://example.test/b", "https://example.test/a", "https://example.test/b"}
	out, e := ExportURLText(context.Background(), urls, URLTextLimits{})
	if e != nil || out != strings.Join(urls, "\n")+"\n" {
		t.Fatal(out, e)
	}
	for _, v := range [][]string{{"https://example.test/a", "https://u:secret@example.test/b"}, {"https://example.test/a\nhttps://other.test"}} {
		if out, e := ExportURLText(context.Background(), v, URLTextLimits{}); e == nil || out != "" {
			t.Fatal(out, e)
		}
	}
	if out, e := ExportURLText(context.Background(), urls, URLTextLimits{MaxBytes: 1}); e == nil || out != "" {
		t.Fatal(out, e)
	}
	if out, e := ExportURLText(context.Background(), nil, URLTextLimits{}); e != nil || out != "" {
		t.Fatal(out, e)
	}
}
func FuzzURLTextParse(f *testing.F) {
	f.Add("https://example.test/a?a=1&b=2")
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 1<<20 {
			return
		}
		r, e := ParseURLText(context.Background(), s, URLTextLimits{})
		if e != nil {
			return
		}
		if len(r.URLs) > 1000 || r.Occurrences > 1000 {
			t.Fatal("limit")
		}
		for _, raw := range r.URLs {
			if e := ValidateSailListURL(raw); e != nil {
				t.Fatal(e)
			}
		}
	})
}
