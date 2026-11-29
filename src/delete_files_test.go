package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func writeTestFile(t *testing.T, p, body string) {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
}

func exists(p string) bool { _, e := os.Lstat(p); return e == nil }

func removeWithFiles(t *testing.T, a *App, ids ...string) (deleteResult, int) {
	t.Helper()
	w := repairRequest(t, a, "remove-with-files", map[string]interface{}{"IDs": ids})
	var r deleteResult
	if w.Code == 200 {
		json.Unmarshal(w.Body.Bytes(), &r)
	}
	return r, w.Code
}

func TestRemoveWithFilesDeletesOnlyWhatTheJobOwns(t *testing.T) {
	a := testApp(t)
	f := a.state.Folder
	// A finished download: its file goes. A different file in the same folder stays.
	writeTestFile(t, filepath.Join(f, "done.zip"), "12345")
	writeTestFile(t, filepath.Join(f, "mine-not.txt"), "user file")
	// A failed download: partial data, segment pieces and a staging file go. The user's own file with the same name as the
	// failed download was never made by Sail, so it stays.
	writeTestFile(t, filepath.Join(f, "failed.zip"), "was here before")
	writeTestFile(t, filepath.Join(f, ".sail-fail0001.part"), "partial")
	writeTestFile(t, filepath.Join(f, ".sail-fail0001.part.segment-1"), "seg")
	writeTestFile(t, filepath.Join(f, ".sail-fail0001.publishing"), "stage")
	writeTestFile(t, filepath.Join(f, ".sail-fail0001-join-ab.part"), "join")
	// Another job's partial data and a kept-on-purpose file stay.
	writeTestFile(t, filepath.Join(f, ".sail-other001.part"), "other job")
	writeTestFile(t, filepath.Join(f, ".sail-fail0001.part.keep"), "kept for review")
	// A folder and a link with the job's name are never followed or removed.
	os.MkdirAll(filepath.Join(f, ".sail-fail0001-preserved-x"), 0700)
	writeTestFile(t, filepath.Join(f, ".sail-fail0001-preserved-x", "inside.bin"), "inside")
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "precious.txt"), "outside the folder")
	os.Symlink(filepath.Join(outside, "precious.txt"), filepath.Join(f, ".sail-fail0001.link"))
	a.state.Jobs = []*Job{
		{ID: "done0001", Name: "done.zip", Status: "complete", Total: 5, Done: 5, Folder: f},
		{ID: "fail0001", Name: "failed.zip", Status: "error", Total: 100, Folder: f, Leftovers: []string{filepath.Join(f, ".sail-fail0001.part.keep")}},
		{ID: "other001", Name: "o.zip", Status: "paused", Folder: f},
	}
	r, code := removeWithFiles(t, a, "done0001", "fail0001")
	if code != 200 || r.Entries != 2 {
		t.Fatal(code, r)
	}
	for _, gone := range []string{"done.zip", ".sail-fail0001.part", ".sail-fail0001.part.segment-1", ".sail-fail0001.publishing", ".sail-fail0001-join-ab.part"} {
		if exists(filepath.Join(f, gone)) {
			t.Fatal("should be deleted:", gone)
		}
	}
	for _, stay := range []string{"mine-not.txt", "failed.zip", ".sail-other001.part", ".sail-fail0001.part.keep", ".sail-fail0001-preserved-x/inside.bin", ".sail-fail0001.link"} {
		if !exists(filepath.Join(f, stay)) {
			t.Fatal("should stay:", stay)
		}
	}
	if !exists(filepath.Join(outside, "precious.txt")) {
		t.Fatal("followed a link outside the folder")
	}
	if r.Deleted != 5 || r.Kept < 3 {
		t.Fatal(r)
	}
	if len(a.state.Jobs) != 1 || a.state.Jobs[0].ID != "other001" {
		t.Fatal("entries not removed")
	}
}

func TestRemoveWithFilesKeepsChangedAndSharedAndActive(t *testing.T) {
	a := testApp(t)
	f := a.state.Folder
	writeTestFile(t, filepath.Join(f, "changed.bin"), "now a different size")
	writeTestFile(t, filepath.Join(f, "same.bin"), "abc")
	writeTestFile(t, filepath.Join(f, ".sail-run00001.part"), "running data")
	a.state.Jobs = []*Job{
		{ID: "chng0001", Name: "changed.bin", Status: "complete", Total: 3, Folder: f},
		{ID: "same0001", Name: "same.bin", Status: "complete", Total: 3, Folder: f},
		{ID: "same0002", Name: "same.bin", Status: "complete", Total: 3, Folder: f},
		{ID: "esc00001", Name: "../escape.bin", Status: "complete", Total: 3, Folder: f},
		{ID: "run00001", Name: "r.bin", Status: "downloading", Running: true, Folder: f},
	}
	writeTestFile(t, filepath.Join(filepath.Dir(f), "escape.bin"), "abc")
	defer os.Remove(filepath.Join(filepath.Dir(f), "escape.bin"))
	r, code := removeWithFiles(t, a, "chng0001", "same0001", "esc00001")
	if code != 200 || r.Deleted != 0 {
		t.Fatal(code, r)
	}
	for _, p := range []string{filepath.Join(f, "changed.bin"), filepath.Join(f, "same.bin"), filepath.Join(filepath.Dir(f), "escape.bin")} {
		if !exists(p) {
			t.Fatal("should stay:", p)
		}
	}
	// A running download refuses the whole request and nothing is deleted.
	r, code = removeWithFiles(t, a, "same0002", "run00001")
	if code == 200 || !exists(filepath.Join(f, "same.bin")) || !exists(filepath.Join(f, ".sail-run00001.part")) || len(a.state.Jobs) != 2 {
		t.Fatal(code, r, len(a.state.Jobs))
	}
}

func TestRemoveWithFilesVideoAndTempFolder(t *testing.T) {
	a := testApp(t)
	f := a.state.Folder
	temp := t.TempDir()
	v := &Job{ID: "vid00001", Name: "clip.mp4", Status: "error", IsVideo: true, Folder: f}
	work := a.videoWorkFolder(v)
	writeTestFile(t, filepath.Join(work, "clip.f137.mp4.part"), "video piece")
	writeTestFile(t, filepath.Join(f, "other-video.mp4"), "someone else's")
	p := &Job{ID: "tmp00001", Name: "t.zip", Status: "paused", Folder: f, TempFolder: temp}
	writeTestFile(t, filepath.Join(temp, ".sail-tmp00001.part"), "partial in temp")
	writeTestFile(t, filepath.Join(temp, "unrelated.txt"), "keep")
	a.state.Jobs = []*Job{v, p}
	r, code := removeWithFiles(t, a, "vid00001", "tmp00001")
	if code != 200 || exists(work) || exists(filepath.Join(temp, ".sail-tmp00001.part")) {
		t.Fatal(code, r)
	}
	if !exists(filepath.Join(f, "other-video.mp4")) || !exists(filepath.Join(temp, "unrelated.txt")) {
		t.Fatal("deleted a file that is not this job's")
	}
}

func TestRemoveEntryOnlyStillKeepsFiles(t *testing.T) {
	a := testApp(t)
	f := a.state.Folder
	writeTestFile(t, filepath.Join(f, "keep.zip"), "12345")
	writeTestFile(t, filepath.Join(f, ".sail-keep0001.part"), "partial")
	a.state.Jobs = []*Job{{ID: "keep0001", Name: "keep.zip", Status: "complete", Total: 5, Folder: f}}
	w := repairRequest(t, a, "remove-entry", map[string]interface{}{"ID": "keep0001"})
	if w.Code != 200 || len(a.state.Jobs) != 0 || !exists(filepath.Join(f, "keep.zip")) || !exists(filepath.Join(f, ".sail-keep0001.part")) {
		t.Fatal(w.Code, w.Body.String())
	}
}
