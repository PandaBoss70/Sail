package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSameNameOverwriteAndNextNumber(t *testing.T) {
	a := testApp(t)
	f := t.TempDir()
	os.WriteFile(filepath.Join(f, "file.zip"), []byte("old"), 0600)
	os.WriteFile(filepath.Join(f, "file (1).zip"), []byte("one"), 0600)
	j := prepareTest(t, a, "file.zip")
	// Add a number: the next free one, (2), because (1) is taken.
	got, err := a.suggestUnusedFilename(j.ID, f, "file.zip")
	if err != nil || got != "file (2).zip" {
		t.Fatalf("suggested %q %v", got, err)
	}
	// Without the choice the existing file is refused and kept.
	w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "queue", "Name": "file.zip", "Folder": f})
	if w.Code == 200 {
		t.Fatal("overwrote without the choice")
	}
	if d, _ := os.ReadFile(filepath.Join(f, "file.zip")); string(d) != "old" {
		t.Fatal("file changed")
	}
	// Overwrite chosen: the job is accepted, but the old file stays until the new
	// download is published; a queued download that fails must not have deleted it.
	w = repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "queue", "Name": "file.zip", "Folder": f, "Overwrite": true})
	if w.Code != 200 || j.Status != "queued" {
		t.Fatal(w.Body.String())
	}
	if !j.OverwriteDestination {
		t.Fatal("the Overwrite choice was not recorded on the job")
	}
	if d, _ := os.ReadFile(filepath.Join(f, "file.zip")); string(d) != "old" {
		t.Fatal("old file was removed at decision time")
	}
	if d, _ := os.ReadFile(filepath.Join(f, "file (1).zip")); string(d) != "one" {
		t.Fatal("other files must stay")
	}
	if a.overwriteOnce {
		t.Fatal("overwrite flag must not stay on")
	}
}
