package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDuplicateLinksPreference(t *testing.T) {
	a := testApp(t)
	a.state.Folder = t.TempDir()
	a.queueByID("main").Folder = a.state.Folder
	if a.state.DuplicateLinks != "" {
		t.Fatal("default must be ask")
	}
	if w := repairRequest(t, a, "duplicate-links", map[string]interface{}{"DuplicateLinks": "overwrite"}); w.Code != 400 {
		t.Fatal("bad value accepted")
	}
	if w := repairRequest(t, a, "duplicate-links", map[string]interface{}{}); w.Code != 400 {
		t.Fatal("missing value accepted")
	}
	es := []BatchAdmissionEntry{{URL: "https://example.com/a.bin", Name: "a.bin"}}
	if _, e := a.admitBatch(es, "main", "", "r1"); e != nil {
		t.Fatal(e)
	}
	before := len(a.state.Jobs)
	first := a.state.Jobs[0].Name + a.state.Jobs[0].URL + a.state.Jobs[0].Status
	// ask: refuse.
	if _, e := a.admitBatch(es, "main", "", "r2"); e == nil {
		t.Fatal("ask must refuse")
	}
	// skip: nothing added, nothing changed.
	if w := repairRequest(t, a, "duplicate-links", map[string]interface{}{"DuplicateLinks": "skip"}); w.Code != 200 {
		t.Fatal(w.Code)
	}
	ids, e := a.admitBatch(es, "main", "", "r3")
	if e != nil || len(ids) != 0 || len(a.state.Jobs) != before {
		t.Fatal("skip added", ids, e)
	}
	// rename: added under a new name; the existing job is untouched.
	if w := repairRequest(t, a, "duplicate-links", map[string]interface{}{"DuplicateLinks": "rename"}); w.Code != 200 {
		t.Fatal(w.Code)
	}
	ids, e = a.admitBatch(es, "main", "", "r4")
	if e != nil || len(ids) != 1 || len(a.state.Jobs) != before+1 {
		t.Fatal("rename failed", ids, e)
	}
	if got := a.state.Jobs[before].Name; got != "a (2).bin" {
		t.Fatal("name", got)
	}
	if a.state.Jobs[0].Name+a.state.Jobs[0].URL+a.state.Jobs[0].Status != first {
		t.Fatal("existing job changed")
	}
	// An existing file on disk is never reused as the new name.
	dir := a.state.Jobs[before].Folder
	if e := os.WriteFile(filepath.Join(dir, "a (3).bin"), []byte("x"), 0o600); e != nil {
		t.Fatal(e)
	}
	ids, e = a.admitBatch(es, "main", "", "r5")
	if e != nil || len(ids) != 1 {
		t.Fatal(e)
	}
	if got := a.state.Jobs[before+1].Name; got != "a (4).bin" {
		t.Fatal("name", got)
	}
	// persisted
	if b, e := newApp(a.dir); e != nil || b.state.DuplicateLinks != "rename" {
		t.Fatal("not persisted", e)
	}
}

func TestDuplicateLinksCompoundExtensionAndIntraBatch(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	a.state.Folder = dir
	a.queueByID("main").Folder = dir
	a.state.DuplicateLinks = "rename"
	es := []BatchAdmissionEntry{{URL: "https://example.com/x.tar.gz", Name: "x.tar.gz"}, {URL: "https://example.com/x.tar.gz", Name: "x.tar.gz"}}
	ids, e := a.admitBatch(es, "main", "", "c1")
	if e != nil || len(ids) != 2 || a.state.Jobs[1].Name != "x (2).tar.gz" || a.state.Jobs[0].Name != "x.tar.gz" {
		t.Fatal(ids, e, a.state.Jobs[len(a.state.Jobs)-1].Name)
	}
	a.state.DuplicateLinks = "skip"
	ids, e = a.admitBatch([]BatchAdmissionEntry{{URL: "https://example.com/y.bin", Name: "y.bin"}, {URL: "https://example.com/y.bin", Name: "y.bin"}}, "main", "", "c2")
	if e != nil || len(ids) != 1 {
		t.Fatal("first kept, repeat skipped:", ids, e)
	}
}
