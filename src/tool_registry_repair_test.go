package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A selected package whose folder was deleted must not stop the registry from opening: the tools check has to report it
// as damaged and the repair has to be able to install a fresh copy.
func TestRegistryOpensWithMissingPackage(t *testing.T) {
	root := t.TempDir()
	id := strings.Repeat("a", 64)
	if !validManagedPackageID(id) {
		id = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	}
	if e := os.WriteFile(filepath.Join(root, "active.json"), []byte(`{"yt-dlp":"`+id+`"}`), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := openToolRegistry(root); e == nil {
		t.Fatal("strict open should refuse a missing package")
	}
	r, e := openToolRegistryRepairable(root)
	if e != nil {
		t.Fatal("repairable open failed:", e)
	}
	sel, release := r.acquire()
	defer release()
	if sel["yt-dlp"] != id {
		t.Fatal("selection lost")
	}
	if !damagedManagedGroups(r, sel)["yt-dlp"] {
		t.Fatal("missing package not reported as damaged")
	}
	if _, rel, e := r.acquireVerified(); e == nil {
		rel()
		t.Fatal("launch must still refuse a damaged package")
	}
}

func TestRegistryUnreadableMetadataIsMovedAside(t *testing.T) {
	root := t.TempDir()
	if e := os.WriteFile(filepath.Join(root, "active.json"), []byte("{broken"), 0600); e != nil {
		t.Fatal(e)
	}
	r, e := openToolRegistryRepairable(root)
	if e != nil {
		t.Fatal(e)
	}
	if len(r.selected) != 0 {
		t.Fatal("should start empty")
	}
	if _, e := os.Stat(filepath.Join(root, "active.json")); !os.IsNotExist(e) {
		t.Fatal("broken metadata still in place")
	}
	m, _ := filepath.Glob(filepath.Join(root, "quarantined-active-*.json"))
	if len(m) != 1 {
		t.Fatal("broken metadata was not kept aside")
	}
}

// The user deletes the whole tools root, one tool folder, or one tool file. Each must be reported and repaired in place,
// both for a registry reopened after a restart and for one still held in memory.
func TestDeletedToolsAtAnyLevelRecover(t *testing.T) {
	rel := ToolRelease{Version: "v2.9.8", Asset: "deno.zip", URL: "https://github.com/denoland/deno/releases/download/v2.9.8/deno-x86_64-pc-windows-msvc.zip", SHA256: strings.Repeat("c", 64), Size: 10}
	cases := map[string]func(root, id string){
		"root":     func(root, id string) { os.RemoveAll(root) },
		"packages": func(root, id string) { os.RemoveAll(filepath.Join(root, "packages")) },
		"group":    func(root, id string) { os.RemoveAll(filepath.Join(root, "packages", "deno")) },
		"folder":   func(root, id string) { os.RemoveAll(filepath.Join(root, "packages", "deno", id)) },
		"file":     func(root, id string) { os.Remove(filepath.Join(root, "packages", "deno", id, "deno.exe")) },
	}
	for name, del := range cases {
		for _, reopen := range []bool{false, true} {
			root := filepath.Join(t.TempDir(), "managed-tools")
			r, e := openToolRegistryRepairable(root)
			if e != nil {
				t.Fatal(name, e)
			}
			id := installTestDeno(t, r, rel)
			if e := r.switchSelection(ManagedToolSelection{"deno": id}); e != nil {
				t.Fatal(name, e)
			}
			del(root, id)
			if reopen {
				if r, e = openToolRegistryRepairable(root); e != nil {
					t.Fatal(name, "reopen", e)
				}
			}
			sel, release := r.acquire()
			damaged := damagedManagedGroups(r, sel)["deno"]
			release()
			if name != "root" || !reopen { // a deleted root with no metadata left simply has nothing selected
				if !damaged && len(sel) > 0 {
					t.Fatal(name, reopen, "deletion not reported as damaged")
				}
			}
			id2 := installTestDeno(t, r, rel)
			if e := r.switchSelection(ManagedToolSelection{"deno": id2}); e != nil {
				t.Fatal(name, reopen, "repair failed:", e)
			}
			sel, release = r.acquire()
			bad := damagedManagedGroups(r, sel)
			release()
			if len(bad) != 0 || sel["deno"] != id2 {
				t.Fatal(name, reopen, "not repaired", bad)
			}
			if _, rel2, e := r.acquireVerified(); e != nil {
				t.Fatal(name, reopen, "repaired package refused:", e)
			} else {
				rel2()
			}
		}
	}
}
