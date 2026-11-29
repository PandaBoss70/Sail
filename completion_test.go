package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCompletedPathGuards(t *testing.T) {
	a := testApp(t)
	a.state.Folder = t.TempDir()
	j := &Job{Status: "complete", Name: "done.zip", Folder: a.state.Folder}
	if _, e := a.completedPath(j); e == nil {
		t.Fatal("missing file accepted")
	}
	os.WriteFile(filepath.Join(j.Folder, j.Name), []byte("exact"), 0600)
	if _, e := a.completedPath(j); e != nil {
		t.Fatal(e)
	}
	j.Running = true
	if _, e := a.completedPath(j); e == nil {
		t.Fatal("active accepted")
	}
	j.Running = false
	j.Status = "error"
	if _, e := a.completedPath(j); e == nil {
		t.Fatal("error accepted")
	}
	j.Status = "complete"
	j.Name = "../outside.zip"
	if _, e := a.completedPath(j); e == nil {
		t.Fatal("path escape accepted")
	}
}
