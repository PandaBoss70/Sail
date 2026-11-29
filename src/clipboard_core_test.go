package main

import (
	"strings"
	"testing"
	"time"
)

func TestClipboardExtract(t *testing.T) {
	txt := "see https://a.example.org/x.zip, and (http://b.example.org/y.bin). ftp://c.example.org/z file:///etc/passwd https://u:p@d.example.org/q javascript:alert(1) https://a.example.org/x.zip " + strings.Repeat("https://h.example.org/"+strings.Repeat("a", 3000), 1)
	got := extractClipboardLinks(txt)
	if len(got) != 2 || got[0] != "https://a.example.org/x.zip" || got[1] != "http://b.example.org/y.bin" {
		t.Fatalf("%q", got)
	}
	var many strings.Builder
	for i := 0; i < 50; i++ {
		many.WriteString("https://e.example.org/f" + string(rune('a'+i%26)) + string(rune('a'+i/26)) + " ")
	}
	if n := len(extractClipboardLinks(many.String())); n != clipMaxLinks {
		t.Fatal(n)
	}
}

func TestClipboardStoreDedupeExpiryBinding(t *testing.T) {
	now := time.Now()
	s := &clipStore{now: func() time.Time { return now }}
	known := func(u string) bool { return u == "https://a.example.org/known" }
	s.offer([]string{"https://a.example.org/known", "https://a.example.org/new", "https://a.example.org/new"}, known)
	l := s.list()
	if len(l) != 1 {
		t.Fatalf("%v", l)
	}
	if _, ok := s.take(l[0].ID, "https://a.example.org/other"); ok {
		t.Fatal("changed address must not match")
	}
	if _, ok := s.take("nope", l[0].URL); ok {
		t.Fatal("wrong id")
	}
	now = now.Add(clipTTL + time.Second)
	if _, ok := s.take(l[0].ID, l[0].URL); ok || len(s.list()) != 0 {
		t.Fatal("expired prompt must be gone")
	}
	s.offer([]string{"https://a.example.org/new"}, nil)
	l = s.list()
	if u, ok := s.take(l[0].ID, l[0].URL); !ok || u != l[0].URL {
		t.Fatal("live take failed")
	}
	if _, ok := s.take(l[0].ID, l[0].URL); ok {
		t.Fatal("take is single use")
	}
}
