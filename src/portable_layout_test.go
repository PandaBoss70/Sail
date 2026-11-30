package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDataFolderIsSailDataNextToProgram(t *testing.T) {
	t.Setenv("SAIL_DATA_DIR", "")
	exe := t.TempDir()
	d, e := sailDataDir(exe)
	if e != nil || d != filepath.Join(exe, "SailData") {
		t.Fatal(d, e)
	}
	t.Setenv("SAIL_DATA_DIR", "/x/y")
	if d, _ := sailDataDir(exe); d != "/x/y" {
		t.Fatal("explicit folder must win", d)
	}
	if !portableCopy(exe) {
		t.Fatal("always portable")
	}
}

func TestOldGuestFolderMovesUpOnce(t *testing.T) {
	t.Setenv("SAIL_DATA_DIR", "")
	exe := t.TempDir()
	old := filepath.Join(exe, "SailData", "guest")
	os.MkdirAll(filepath.Join(old, "credentials"), 0o700)
	os.WriteFile(filepath.Join(old, "state.json"), []byte(`{"old":1}`), 0o600)
	os.WriteFile(filepath.Join(old, "sail.log"), []byte("log"), 0o600)
	d, _ := sailDataDir(exe)
	if b, _ := os.ReadFile(filepath.Join(d, "state.json")); string(b) != `{"old":1}` {
		t.Fatal("state not moved", string(b))
	}
	if _, e := os.Stat(filepath.Join(d, "credentials")); e != nil {
		t.Fatal("folder not moved")
	}
	if _, e := os.Stat(old); e == nil {
		t.Fatal("empty guest folder left behind")
	}
	// Current data is never overwritten by an old folder.
	os.MkdirAll(old, 0o700)
	os.WriteFile(filepath.Join(old, "state.json"), []byte(`{"stale":1}`), 0o600)
	sailDataDir(exe)
	if b, _ := os.ReadFile(filepath.Join(d, "state.json")); string(b) != `{"old":1}` {
		t.Fatal("current state overwritten", string(b))
	}
}
