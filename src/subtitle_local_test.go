package main

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"
)

func TestSaveLocalSubtitle(t *testing.T) {
	a := &App{dir: t.TempDir()}
	h := strings.Repeat("ab", 20)
	enc := base64.StdEncoding.EncodeToString([]byte("1\n00:00:01,000 --> 00:00:02,000\nمرحبا\n"))
	p, err := a.saveLocalSubtitle(h, "movie.ar.srt", enc)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "مرحبا") || !strings.HasSuffix(p, "chosen.srt") || !strings.HasPrefix(p, a.subtitleDir()) {
		t.Fatal(p, string(b))
	}
	for _, c := range []struct{ h, n, d string }{
		{"../x", "a.srt", enc}, {h, "a.exe", enc}, {h, "../../a.srt", "!!notbase64"}, {h, "a.srt", ""},
		{h, "a.srt", base64.StdEncoding.EncodeToString(make([]byte, 6<<20))},
	} {
		if _, err := a.saveLocalSubtitle(c.h, c.n, c.d); err == nil {
			t.Fatalf("accepted %+v", c.n)
		}
	}
}
