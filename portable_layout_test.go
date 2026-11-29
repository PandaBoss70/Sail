package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSailDataDirPrecedence(t *testing.T) {
	exe := t.TempDir()
	t.Setenv("SAIL_DATA_DIR", "")
	// installed layout
	d, e := sailDataDir(exe)
	if e == nil && (!strings.HasSuffix(d, filepath.Join("SailDownloads", edition)) || strings.HasPrefix(d, exe)) {
		t.Fatal("installed layout", d)
	}
	// marker file -> portable beside the program
	if e := os.WriteFile(filepath.Join(exe, portableMarker), []byte("portable"), 0o600); e != nil {
		t.Fatal(e)
	}
	if d, e := sailDataDir(exe); e != nil || d != filepath.Join(exe, "SailData", edition) {
		t.Fatal("portable", d, e)
	}
	// explicit override wins
	t.Setenv("SAIL_DATA_DIR", "/x/y")
	if d, _ := sailDataDir(exe); d != "/x/y" {
		t.Fatal("override", d)
	}
}

func TestPortableMarkerMustBeRegularFile(t *testing.T) {
	exe := t.TempDir()
	if portableCopy(exe) {
		t.Fatal("empty dir is portable")
	}
	if e := os.Mkdir(filepath.Join(exe, portableMarker), 0o700); e != nil {
		t.Fatal(e)
	}
	if portableCopy(exe) {
		t.Fatal("directory counted")
	}
	os.Remove(filepath.Join(exe, portableMarker))
	if e := os.Symlink("/etc/hostname", filepath.Join(exe, portableMarker)); e != nil {
		t.Skip("no symlinks")
	}
	if portableCopy(exe) {
		t.Fatal("symlink counted")
	}
}

func TestPortableMarkerAlwaysUsesPerEditionFolder(t *testing.T) {
	exe := t.TempDir()
	t.Setenv("SAIL_DATA_DIR", "")
	os.WriteFile(filepath.Join(exe, portableMarker), []byte("x"), 0o600)
	os.MkdirAll(filepath.Join(exe, "SailData"), 0o700)
	os.WriteFile(filepath.Join(exe, "SailData", "state.json"), []byte("{}"), 0o600)
	if d, _ := sailDataDir(exe); d != filepath.Join(exe, "SailData", edition) {
		t.Fatal(d)
	}
}
