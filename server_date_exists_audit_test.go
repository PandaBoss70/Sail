package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditV2InstallDateStageExistingFinalMessage(t *testing.T) {
	d := t.TempDir()
	st, fin := filepath.Join(d, "stage"), filepath.Join(d, "final")
	os.WriteFile(st, []byte("x"), 0600)
	os.WriteFile(fin, []byte("keep"), 0600)
	f, _ := os.OpenFile(st, os.O_RDWR, 0)
	defer f.Close()
	e := installDateStage(f, st, fin)
	b, _ := os.ReadFile(fin)
	if e == nil || !strings.Contains(e.Error(), "Destination already exists") || string(b) != "keep" {
		t.Fatal(e, string(b))
	}
}
