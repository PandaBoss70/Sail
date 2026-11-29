package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReplacementAddressChecksEveryRetainedByte(t *testing.T) {
	original := bytes.Repeat([]byte("correct-"), 20000)
	wrong := append([]byte(nil), original...)
	wrong[40000] = 'X'
	server := func(data []byte) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", "\"same-label\"")
			http.ServeContent(w, r, "a.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
		}))
	}
	bad := server(wrong)
	defer bad.Close()
	good := server(original)
	defer good.Close()
	a := testApp(t)
	j := &Job{ID: "refresh", URL: "https://example.com/expired", Name: "refresh.bin", Status: "error", ETag: "\"same-label\"", Done: 65536, Total: int64(len(original))}
	a.state.Jobs = []*Job{j}
	_, part := a.paths(j)
	os.MkdirAll(filepath.Dir(part), 0700)
	if e := os.WriteFile(part, original[:65536], 0600); e != nil {
		t.Fatal(e)
	}
	if e := a.replaceDownloadAddress(context.Background(), j.ID, bad.URL); e == nil || j.URL != "https://example.com/expired" {
		t.Fatal("different same-etag data accepted", e)
	}
	if e := a.replaceDownloadAddress(context.Background(), j.ID, good.URL); e != nil {
		t.Fatal(e)
	}
	if j.URL != good.URL || j.Status != "paused" || j.Done != 65536 {
		t.Fatal("replacement changed progress")
	}
	kept, e := os.ReadFile(part)
	if e != nil || !bytes.Equal(kept, original[:65536]) {
		t.Fatal("partial changed", e)
	}
}
func TestReplacementMissingValidatorAndSaveRollback(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: "r", URL: "https://example.com/old", Name: "r.bin", Status: "paused", Done: 10, Total: 100}
	a.state.Jobs = []*Job{j}
	if a.replaceDownloadAddress(context.Background(), j.ID, "https://example.com/new") == nil {
		t.Fatal("unsafe missing-validator replacement")
	}
	j.Done = 0
	old := j.URL
	a.dir = filepath.Join(a.dir, "bad")
	os.WriteFile(a.dir, []byte("x"), 0600)
	if a.replaceDownloadAddress(context.Background(), j.ID, "https://example.com/new") == nil || j.URL != old {
		t.Fatal("save failure changed URL")
	}
}
func TestPropertyEditsPersistWithoutMovingOrStarting(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: "p", Name: "file.bin", URL: "https://example.com/a", Status: "paused", Folder: a.state.Folder}
	a.state.Jobs = []*Job{j}
	if e := a.setJobProperties(j.ID, "a description", "https://example.com/page"); e != nil {
		t.Fatal(e)
	}
	if j.Status != "paused" || j.Running || j.Name != "file.bin" {
		t.Fatal("properties started/moved job")
	}
	b, e := newApp(a.dir)
	if e != nil || b.state.Jobs[0].Description != "a description" || b.state.Jobs[0].Referrer != "https://example.com/page" {
		t.Fatal("properties not persistent", e)
	}
	if a.setJobProperties(j.ID, "bad", "javascript:alert(1)") == nil || j.Description != "a description" {
		t.Fatal("invalid input mutated")
	}
	a.dir = filepath.Join(a.dir, "bad")
	os.WriteFile(a.dir, []byte("x"), 0600)
	if a.setJobProperties(j.ID, "changed", "") == nil || j.Description != "a description" {
		t.Fatal("failed save mutated")
	}
}
func TestVideoReferrerArguments(t *testing.T) {
	base := []string{"--ignore-config"}
	a := videoReferrerArgs(base, "https://example.test/watch?q=1")
	if len(a) != 3 || a[1] != "--referer" || a[2] != "https://example.test/watch?q=1" {
		t.Fatal(a)
	}
	for _, s := range []string{"", "https://u:p@example.com/a", "file:///tmp/a", "https://example.test/\r\nHeader:x"} {
		if len(videoReferrerArgs([]string{"base"}, s)) != 1 {
			t.Fatal(s)
		}
	}
}
