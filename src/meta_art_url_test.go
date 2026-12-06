package main

import "testing"

// A record with no wide background must fall back to its poster, so the loading layer and the status window
// are never left black when the source only carries a poster or a scene still.
func TestMetaArtURLFallsBackToPoster(t *testing.T) {
	both := &mediaMeta{Background: "https://images.metahub.space/background/tt1/img", Poster: "https://images.metahub.space/poster/tt1/img"}
	if got := metaArtURL(both, "bg"); got != both.Background {
		t.Fatalf("a wide background must win, got %q", got)
	}
	onlyPoster := &mediaMeta{Poster: "https://images.metahub.space/poster/tt2/img"}
	if got := metaArtURL(onlyPoster, "bg"); got != onlyPoster.Poster {
		t.Fatalf("poster fallback: got %q", got)
	}
	if got := metaArtURL(&mediaMeta{}, "bg"); got != "" {
		t.Fatalf("nothing to show must stay empty, got %q", got)
	}
	if got := metaArtURL(onlyPoster, "logo"); got != "" {
		t.Fatalf("the logo slot must not borrow the poster, got %q", got)
	}
	if got := metaArtURL(nil, "bg"); got != "" {
		t.Fatalf("nil record: got %q", got)
	}
}

// A frame is only captured when the title has no artwork of its own, so the capture never runs for a title
// that already has a backdrop or a poster.
func TestMetaWantsFrameOnlyWhenNoArtwork(t *testing.T) {
	a := testApp(t)
	dir := a.dir
	hash := "0123456789abcdef0123456789abcdef01234567"
	if a.metaWantsFrame(hash) {
		t.Fatal("no resolved record means no frame")
	}
	metaCacheWrite(dir, hash, &metaCacheEntry{Query: "x", Meta: &mediaMeta{Title: "X"}})
	if !a.metaWantsFrame(hash) {
		t.Fatal("a record with no artwork wants a frame")
	}
	metaCacheWrite(dir, hash, &metaCacheEntry{Query: "x", Meta: &mediaMeta{Title: "X", Poster: "https://images.metahub.space/poster/tt3/img"}})
	if a.metaWantsFrame(hash) {
		t.Fatal("a poster means no frame is needed")
	}
	metaCacheWrite(dir, hash, &metaCacheEntry{Query: "x", Meta: &mediaMeta{Title: "X", Background: "https://images.metahub.space/b.jpg"}})
	if a.metaWantsFrame(hash) {
		t.Fatal("a wide backdrop means no frame is needed")
	}
	if a.playingFileIndex(hash) != -1 {
		t.Fatal("no stream means no playing file index")
	}
}
