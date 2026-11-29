package main

import (
	"testing"
	"time"
)

func TestSyncCandidateReviewOneUseExpiryGeneration(t *testing.T) {
	var reviews syncCandidateReviews
	defer reviews.clear()
	first := reviews.store(syncCandidateReviewEntry{member: "old", identity: sailSyncIdentity{ETag: `"old"`, Size: 1}, expires: time.Now().Add(20 * time.Millisecond)})
	newer := reviews.store(syncCandidateReviewEntry{member: "new", identity: sailSyncIdentity{ETag: `"new"`, Size: 2}, expires: time.Now().Add(time.Hour)})
	time.Sleep(30 * time.Millisecond)
	if _, ok := reviews.consume(first.Token, time.Now()); ok {
		t.Fatal("old review consumed")
	}
	got, ok := reviews.consume(newer.Token, time.Now())
	if !ok || got.member != "new" {
		t.Fatal("old timer erased new review")
	}
	if _, ok = reviews.consume(newer.Token, time.Now()); ok {
		t.Fatal("review reused")
	}
	expired := reviews.store(syncCandidateReviewEntry{expires: time.Now().Add(-time.Second)})
	if _, ok = reviews.consume(expired.Token, time.Now()); ok {
		t.Fatal("expired review consumed")
	}
}
