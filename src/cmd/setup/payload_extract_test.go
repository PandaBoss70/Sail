package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// When the real package is embedded (a private test build), it must extract cleanly: Sail.exe present, no path
// escapes, no SailData. The committed placeholder payload.zip is tiny and skips this test.
func TestEmbeddedPayloadExtracts(t *testing.T) {
	fi, err := os.Stat("payload.zip")
	if err != nil || fi.Size() < 1<<20 {
		t.Skip("placeholder payload")
	}
	data, err := os.ReadFile("payload.zip")
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	n, err := extractPackage(zr, dir)
	if err != nil {
		t.Fatal(err)
	}
	if n < 10 {
		t.Fatalf("only %d files extracted", n)
	}
	if _, err := os.Stat(filepath.Join(dir, "Sail.exe")); err != nil {
		t.Fatal("Sail.exe missing after extraction")
	}
	if _, err := os.Stat(filepath.Join(dir, "SailData")); !os.IsNotExist(err) {
		t.Fatal("extraction must never create SailData")
	}
}
