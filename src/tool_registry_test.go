package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegistryLeasePreventsSwitchAndAtomicWrite(t *testing.T) {
	r, e := openToolRegistry(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	snapshot, release := r.acquire()
	if len(snapshot) != 0 {
		t.Fatal(snapshot)
	}
	if e = r.switchSelection(ManagedToolSelection{}); e == nil {
		t.Fatal("switch during active lease")
	}
	release()
	if e = r.switchSelection(ManagedToolSelection{}); e != nil {
		t.Fatal(e)
	}
	reopened, e := openToolRegistry(r.root)
	if e != nil || len(reopened.selected) != 0 {
		t.Fatal(e)
	}
	r.selected = ManagedToolSelection{"deno": "old"}
	os.Remove(filepath.Join(r.root, "active.json"))
	os.Mkdir(filepath.Join(r.root, "active.json"), 0700)
	if e = r.switchSelection(ManagedToolSelection{}); e == nil || r.selected["deno"] != "old" {
		t.Fatal("failed registry write changed selection")
	}
}
func TestRegistryRejectsPathInjection(t *testing.T) {
	for _, s := range []string{`{"deno":"../escape"}`, `{"unknown":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, `[]`} {
		root := t.TempDir()
		os.WriteFile(filepath.Join(root, "active.json"), []byte(s), 0600)
		if _, e := openToolRegistry(root); e == nil {
			t.Fatal(s)
		}
	}
}
func TestToolLeaseDoubleReleaseSafe(t *testing.T) {
	r, _ := openToolRegistry(t.TempDir())
	_, release := r.acquire()
	release()
	release()
	if e := r.switchSelection(ManagedToolSelection{}); e != nil {
		t.Fatal(e)
	}
}
func TestVerifiedLeaseRejectsMissingPackageAndReleases(t *testing.T) {
	r, _ := openToolRegistry(t.TempDir())
	r.selected = ManagedToolSelection{"deno": strings.Repeat("a", 64)}
	if _, _, e := r.acquireVerified(); e == nil {
		t.Fatal("missing package leased")
	}
	r.selected = ManagedToolSelection{}
	if e := r.switchSelection(ManagedToolSelection{}); e != nil {
		t.Fatal("failed verification leaked read lease", e)
	}
}
