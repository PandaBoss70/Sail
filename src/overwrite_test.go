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
	// Overwrite chosen: the old file is replaced and the job is accepted.
	w = repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "queue", "Name": "file.zip", "Folder": f, "Overwrite": true})
	if w.Code != 200 || j.Status != "queued" {
		t.Fatal(w.Body.String())
	}
	if _, e := os.Stat(filepath.Join(f, "file.zip")); !os.IsNotExist(e) {
		t.Fatal("old file should be gone before the new download writes it")
	}
	if d, _ := os.ReadFile(filepath.Join(f, "file (1).zip")); string(d) != "one" {
		t.Fatal("other files must stay")
	}
	if a.overwriteOnce {
		t.Fatal("overwrite flag must not stay on")
	}
}
