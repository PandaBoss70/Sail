package main

import (
	"strings"
	"testing"
)

func TestFilenameRulesAdopted(t *testing.T) {
	cases := map[string]string{
		"company.pdf": "company.pdf", "COM1.txt": "_COM1.txt", "lpt9": "_lpt9", "nul.tar.gz": "_nul.tar.gz", "COMX": "COMX",
		"aux ": "_aux", "../a/b.txt": "b.txt",
	}
	for in, want := range cases {
		if got := safeName(in); got != want {
			t.Fatal(in, got, want)
		}
	}
	long := safeName(strings.Repeat("a", 300) + ".mkv")
	if len([]rune(long)) != 120 || !strings.HasSuffix(long, ".mkv") {
		t.Fatal("extension lost", long)
	}
	if got := safeName("à¸­.txt"); got != "อ.txt" {
		t.Fatal(got)
	}
	if got := safeName("café.txt"); got != "café.txt" {
		t.Fatal(got)
	}
	heads := map[string]string{
		`attachment; filename="a b.zip"`:                                              "a b.zip",
		`attachment; filename=plain.txt`:                                              "plain.txt",
		`attachment; filename="fallback.txt"; filename*=UTF-8''%E2%82%AC%20rates.txt`: "€ rates.txt",
		`attachment; filename*=iso-8859-1''caf%E9.txt`:                                "café.txt",
		`attachment; filename=café.zip`:                                               "café.zip",
		`inline; filename="quo\"te.txt"`:                                              `quo"te.txt`,
		`attachment`:                                                                  "",
	}
	for in, want := range heads {
		if got := parseDispositionName(in); got != want {
			t.Fatal(in, got, want)
		}
	}
	if nameWithMIMEExtension("photo", "image/webp") != "photo.webp" || nameWithMIMEExtension("photo.png", "image/webp") != "" || nameWithMIMEExtension("x", "application/octet-stream") != "" {
		t.Fatal("mime extension")
	}
}
