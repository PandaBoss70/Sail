package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A failed lookup used to be final: the torrent showed "No match found" for good while the manual search
// worked. A failure is now retried after metaFailRetry, and a fresh one is still served from the record.
func TestFailedMetaLookupIsRetriedAfterTheWindow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"metas":[]}`))
	}))
	defer srv.Close()
	oldC, oldT, oldJ, oldA := cinemetaBase, tvmazeBase, jikanBase, anilistBase
	defer func() { cinemetaBase, tvmazeBase, jikanBase, anilistBase = oldC, oldT, oldJ, oldA }()
	cinemetaBase, tvmazeBase, jikanBase, anilistBase = srv.URL, srv.URL, srv.URL, srv.URL

	a := testApp(t)
	hash := "7123456789abcdef0123456789abcdef01234567"
	metaCacheWrite(a.dir, hash, &metaCacheEntry{Query: "Some.Show.S01E01", Failed: true})
	if e := a.metaLookup(hash, "Some.Show.S01E01", false); e == nil || !e.Failed {
		t.Fatalf("a fresh failure should be served from the record, got %+v", e)
	}
	// Older than the window: the sources are asked again instead of the record being final. The record is
	// written straight to disk because metaCacheWrite stamps the time itself.
	old, _ := json.Marshal(&metaCacheEntry{Query: "Some.Show.S01E01", Failed: true, Updated: time.Now().Add(-metaFailRetry - time.Minute)})
	if e := os.WriteFile(filepath.Join(metaCacheDir(a.dir), hash+".json"), old, 0o600); e != nil {
		t.Fatal(e)
	}
	if e := a.metaLookup(hash, "Some.Show.S01E01", false); e == nil || !e.Pending {
		t.Fatalf("a stale failure should be looked up again, got %+v", e)
	}
}

// A lookup where nothing answered is recorded with its reason, so the card says the connection is at fault
// instead of claiming that no source knows the title. The record is still retried after metaFailRetry.
func TestMetaLookupRecordsNoAnswerReason(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer srv.Close()
	oldC, oldT, oldJ, oldA := cinemetaBase, tvmazeBase, jikanBase, anilistBase
	defer func() { cinemetaBase, tvmazeBase, jikanBase, anilistBase = oldC, oldT, oldJ, oldA }()
	cinemetaBase, tvmazeBase, jikanBase, anilistBase = srv.URL, srv.URL, srv.URL, srv.URL

	a := testApp(t)
	hash := "8123456789abcdef0123456789abcdef01234567"
	if e := a.metaLookup(hash, "Some.Show.S01E01.1080p", false); e == nil || !e.Pending {
		t.Fatalf("the first look runs in the background, got %+v", e)
	}
	var rec *metaCacheEntry
	// The wait must outlast a provider deadline (8-10 s) plus scheduling on a busy machine; the
	// old 10 s window raced the deadline itself and flaked in full-suite runs.
	for i := 0; i < 600; i++ {
		if rec = metaCacheRead(a.dir, hash); rec != nil && rec.Failed {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if rec == nil || !rec.Failed {
		t.Fatal("a lookup where nothing answered must leave a failure record")
	}
	if rec.Reason != "noanswer" {
		t.Fatalf("reason %q, want noanswer so the card says the connection is at fault", rec.Reason)
	}
}

// Clearing the cache removes Sail's own lookup records and nothing else in that folder.
func TestMetaCacheClearRemovesOnlyLookupRecords(t *testing.T) {
	a := testApp(t)
	hash := "0123456789abcdef0123456789abcdef01234567"
	metaCacheWrite(a.dir, hash, &metaCacheEntry{Query: "x", Failed: true})
	keep := filepath.Join(metaCacheDir(a.dir), "notes.txt")
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := a.metaCacheClear()
	if err != nil || n != 1 {
		t.Fatalf("cleared %d, err %v, want 1", n, err)
	}
	if metaCacheRead(a.dir, hash) != nil {
		t.Fatal("the lookup record must be gone")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("a file that is not a lookup record must stay: %v", err)
	}
}
