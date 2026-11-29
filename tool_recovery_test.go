package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExplicitBundledRecoveryQuarantinesBrokenMetadata(t *testing.T) {
	a := testApp(t)
	root := filepath.Join(a.dir, "managed-tools")
	os.MkdirAll(root, 0700)
	os.WriteFile(filepath.Join(root, "active.json"), []byte("broken"), 0600)
	if _, e := openToolRegistry(root); e == nil {
		t.Fatal("broken unexpectedly accepted")
	}
	if e := a.resetManagedToolsToBundled(); e != nil {
		t.Fatal(e)
	}
	r, e := openToolRegistry(root)
	if e != nil || len(r.selected) != 0 {
		t.Fatal(e)
	}
	backups, _ := filepath.Glob(filepath.Join(root, "quarantined-active-*.json"))
	if len(backups) != 1 {
		t.Fatal(backups)
	}
	b, _ := os.ReadFile(backups[0])
	if string(b) != "broken" {
		t.Fatal("not preserved")
	}
	_, release := r.acquire()
	a.toolRegistry = r
	if e = a.resetManagedToolsToBundled(); e == nil {
		t.Fatal("reset while inuse")
	}
	release()
}
