package main

import (
	"testing"
	"time"
)

func TestBuild51ReacherSeasonPackParse(t *testing.T) {
	r := parseReleaseName("Reacher.S01.COMPLETE.720p.AMZN.WEBRip.x264-GalaxyTV[TGx]")
	if r.Title != "Reacher" || r.Season != 1 || r.Adult {
		t.Fatalf("got %+v", r)
	}
}

func TestBuild51AdultParse(t *testing.T) {
	r := parseReleaseName("[MommyGotBoobs] Alena Croft - Sneaky Mom 2 (05.05.2018) rq.mp4")
	if !r.Adult || r.Site != "MommyGotBoobs" || r.Performers != "Alena Croft" || r.SceneTitle != "Sneaky Mom 2" || r.Title != "Sneaky Mom 2" || r.Year != 2018 {
		t.Fatalf("got %+v", r)
	}
	qs := sceneQueries(r, "[MommyGotBoobs] Alena Croft - Sneaky Mom 2 (05.05.2018) rq.mp4")
	if len(qs) == 0 || qs[0] != "Sneaky Mom 2" {
		t.Fatalf("queries %v", qs)
	}
	for _, q := range qs {
		if containsWord(q, "rq") {
			t.Fatalf("rq leaked in %q", q)
		}
	}
}

func containsWord(s, w string) bool {
	for _, f := range splitWords(s) {
		if f == w {
			return true
		}
	}
	return false
}
func splitWords(s string) []string {
	var out []string
	cur := ""
	for _, c := range s {
		if c == ' ' {
			if cur != "" {
				out = append(out, cur)
				cur = ""
			}
		} else {
			cur += string(c)
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func TestBuild51NoAnswerCacheShort(t *testing.T) {
	if metaFailTTL(&metaCacheEntry{Reason: "noanswer"}) != 45*time.Second {
		t.Fatal("noanswer TTL")
	}
	if metaFailTTL(&metaCacheEntry{Reason: ""}) != metaFailRetry {
		t.Fatal("normal TTL")
	}
}

func TestBuild51ArtworkLiveMetahub(t *testing.T) {
	if !metaImageHostOK("https://live.metahub.space/poster/small/tt9288030/img") {
		t.Fatal("live.metahub.space must be allowed (redirect target)")
	}
	if metaImageHostOK("https://evil.example/x.jpg") {
		t.Fatal("evil host allowed")
	}
}
