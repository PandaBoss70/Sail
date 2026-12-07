package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// slowProvider answers only after a delay, or gives up when its context ends.
type slowProvider struct {
	d     time.Duration
	cands []metaCandidate
}

func (s slowProvider) Name() string   { return "slow" }
func (s slowProvider) NeedsKey() bool { return false }
func (s slowProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	select {
	case <-time.After(s.d):
		return s.cands, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (s slowProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error { return nil }
func (s slowProvider) Enrich(ctx context.Context, m *mediaMeta) error                { return nil }

// A source that needs longer than six seconds must still be counted as an answer. Six seconds per source
// was the deadline that killed every source on a machine where the browser was fine.
func TestMetaSearchAllowsSlowSource(t *testing.T) {
	slow := slowProvider{d: 6500 * time.Millisecond, cands: []metaCandidate{
		{Source: "slow", ID: "1", Kind: "series", Title: "Reacher", Year: "2022"},
	}}
	got, answered, asked, unreachable := metaSearch(context.Background(), []metaProvider{slow}, "", "Reacher", 2022, false)
	if answered != 1 || asked != 1 || len(got) != 1 || unreachable {
		t.Fatalf("a 6.5s source must answer: answered=%d asked=%d got=%d unreachable=%v", answered, asked, len(got), unreachable)
	}
}

// Every source failing to get any answer is reported as unreachable, so the card can say the connection is
// the problem instead of claiming no source knows the title.
func TestMetaSearchFlagsUnreachable(t *testing.T) {
	dead1 := &fakeProvider{name: "dead1", searchErr: &metaUnreachable{errors.New("context deadline exceeded")}}
	dead2 := &fakeProvider{name: "dead2", searchErr: &metaUnreachable{errors.New("no such host")}}
	cands, answered, asked, unreachable := metaSearch(context.Background(), []metaProvider{dead1, dead2}, "", "Reacher", 0, false)
	if !unreachable || answered != 0 || asked != 2 || len(cands) != 0 {
		t.Fatalf("unreachable=%v answered=%d asked=%d cands=%d", unreachable, answered, asked, len(cands))
	}
	ok := &fakeProvider{name: "ok"}
	_, _, _, unreachable = metaSearch(context.Background(), []metaProvider{dead1, ok}, "", "Reacher", 0, false)
	if unreachable {
		t.Fatal("a search where one source answered must not be called unreachable")
	}
}

// A cached failure is dropped once the picker finds the title by hand, so the card cannot keep failing.
func TestMetaForgetFailureClearsCachedFailure(t *testing.T) {
	a := testApp(t)
	hash := "0123456789abcdef0123456789abcdef01234567"
	dir := a.dir
	if err := os.MkdirAll(metaCacheDir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	metaCacheWrite(dir, hash, &metaCacheEntry{Query: "x", Failed: true, Reason: "noanswer"})
	a.metaForgetFailure(hash)
	if e := metaCacheRead(dir, hash); e != nil {
		t.Fatalf("cached failure must be gone, got %+v", e)
	}
	metaCacheWrite(dir, hash, &metaCacheEntry{Query: "x", Meta: &mediaMeta{Title: "Reacher"}})
	a.metaForgetFailure(hash)
	if e := metaCacheRead(dir, hash); e == nil || e.Meta == nil {
		t.Fatal("a resolved record must be kept")
	}
	a.metaForgetFailure("../../etc/passwd")
	if _, err := os.Stat(filepath.Join(metaCacheDir(dir), hash+".json")); err != nil {
		t.Fatal("resolved record vanished")
	}
}
