package main

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestBatchNumericPaddingPreview(t *testing.T) {
	spec := BatchRangeSpec{Template: "https://example.test/ملف*.zip?signature=a%2Fb+Q&x=1", Kind: "numbers", From: "98", To: "100", Padding: 2}
	got, e := GenerateBatchRange(context.Background(), spec)
	if e != nil {
		t.Fatal(e)
	}
	want := []string{"https://example.test/ملف98.zip?signature=a%2Fb+Q&x=1", "https://example.test/ملف99.zip?signature=a%2Fb+Q&x=1", "https://example.test/ملف100.zip?signature=a%2Fb+Q&x=1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	p, e := PreviewBatchRange(spec)
	if e != nil || p.Count != 3 || p.First != got[0] || p.Second != got[1] || p.Last != got[2] {
		t.Fatal(p, e)
	}
	spec.From = "0"
	spec.To = "1"
	spec.Padding = 3
	got, e = GenerateBatchRange(context.Background(), spec)
	if e != nil || !strings.Contains(got[0], "000.zip") || !strings.Contains(got[1], "001.zip") {
		t.Fatal(got, e)
	}
}
func TestBatchLettersAndSingle(t *testing.T) {
	s := BatchRangeSpec{Template: "https://example.test/a?part=*&signed=x%2Ay", Kind: "letters", From: "A", To: "C"}
	got, e := GenerateBatchRange(context.Background(), s)
	if e != nil || len(got) != 3 || got[2] != "https://example.test/a?part=C&signed=x%2Ay" {
		t.Fatal(got, e)
	}
	s.From = "z"
	s.To = "z"
	p, e := PreviewBatchRange(s)
	if e != nil || p.Count != 1 || p.Second != "" || p.First != p.Last {
		t.Fatal(p, e)
	}
}
func TestBatchBoundsValidation(t *testing.T) {
	base := BatchRangeSpec{Template: "https://example.test/*.zip", Kind: "numbers", From: "0", To: "999"}
	if g, e := GenerateBatchRange(context.Background(), base); e != nil || len(g) != 1000 {
		t.Fatal(len(g), e)
	}
	mutations := []func(*BatchRangeSpec){func(s *BatchRangeSpec) { s.To = "1000" }, func(s *BatchRangeSpec) { s.To = "18446744073709551615" }, func(s *BatchRangeSpec) { s.From = "18446744073709551616" }, func(s *BatchRangeSpec) { s.From = "-1" }, func(s *BatchRangeSpec) { s.From = "1"; s.To = "0" }, func(s *BatchRangeSpec) { s.Padding = 33 }, func(s *BatchRangeSpec) { s.Limit = 1001 }, func(s *BatchRangeSpec) { s.Template = "https://example.test/no.zip" }, func(s *BatchRangeSpec) { s.Template = "https://example.test/*/*.zip" }, func(s *BatchRangeSpec) { s.Template = "https://*.example.test/file" }, func(s *BatchRangeSpec) { s.Template = "https://example.test/file#*" }, func(s *BatchRangeSpec) { s.Template = "https://u:secret@example.test/*" }, func(s *BatchRangeSpec) { s.Kind = "letters"; s.From = "a"; s.To = "Z" }, func(s *BatchRangeSpec) { s.Kind = "letters"; s.From = "aa"; s.To = "zz" }}
	for n, m := range mutations {
		s := base
		m(&s)
		if out, e := GenerateBatchRange(context.Background(), s); e == nil || out != nil {
			t.Fatalf("case%d accepted %v", n, out)
		}
	}
	base.From = "18446744073709551615"
	base.To = base.From
	p, e := PreviewBatchRange(base)
	if e != nil || p.Count != 1 || !strings.Contains(p.First, "18446744073709551615") {
		t.Fatal(p, e)
	}
	base.From = "0"
	base.To = "1"
	base.Padding = 32
	base.Template = "https://example.test/" + strings.Repeat("x", SailURLMaximumBytes-25) + "*"
	if _, e := GenerateBatchRange(context.Background(), base); e == nil {
		t.Fatal("expanded byte limit ignored")
	}
}
func TestBatchCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if out, e := GenerateBatchRange(ctx, BatchRangeSpec{}); e != context.Canceled || out != nil {
		t.Fatal(out, e)
	}
	if _, e := GenerateBatchRange(nil, BatchRangeSpec{}); e == nil {
		t.Fatal("nil context accepted")
	}
}
func TestURLValidation(t *testing.T) {
	for _, s := range []string{"https://example.test/a%20b?token=a%2Fb+Q&x=1#frag", "https://[2001:db8::1]:8443/file", "http://例子.测试/ملف", "https://example.test/it's.zip"} {
		if e := ValidateSailListURL(s); e != nil {
			t.Fatal(s, e)
		}
	}
	for _, s := range []string{"file:///a", "javascript:x", "https://u:p@example.test/a", "https://example.test/a\r\nx", "https://example.test:65536/a", "https://example.test:/a", "https://example.test/%zz", "https://example.test/\\bad", "https://example.test/\x00", "https://example.test/ a"} {
		if e := ValidateSailListURL(s); e == nil {
			t.Fatal("accepted", s)
		}
	}
}
func FuzzBatchRangeNoPanic(f *testing.F) {
	f.Add("https://example.test/*.zip", "0", "5", 2)
	f.Fuzz(func(t *testing.T, template, from, to string, width int) {
		if len(template) > SailURLMaximumBytes+1 || len(from) > 100 || len(to) > 100 {
			return
		}
		s := BatchRangeSpec{Template: template, Kind: "numbers", From: from, To: to, Padding: width}
		out, e := GenerateBatchRange(context.Background(), s)
		if e == nil {
			if len(out) > 1000 || len(out) < 1 {
				t.Fatal(len(out))
			}
			for _, raw := range out {
				if e := ValidateSailListURL(raw); e != nil {
					t.Fatal(e)
				}
			}
		}
	})
}
