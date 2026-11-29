//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDynamicWindowsCaseOverlapAndAlternatePaths(t *testing.T) {
	if !dynamicPathsOverlap(`C:\Data\Parts`, `c:\data\parts\child`) {
		t.Fatal("case alias missed")
	}
	for _, path := range []string{`C:\data\file:stream`, `\\server\share\data`, `C:\data.\parts`, `C:\data \parts`} {
		if e := validateDynamicPlainPath(path); e == nil {
			t.Fatal("ambiguous path accepted", path)
		}
	}
}
func TestDynamicWindowsJunctionRefusal(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	os.Mkdir(real, 0700)
	junction := filepath.Join(root, "junction")
	command := exec.Command("cmd", "/c", "mklink", "/J", junction, real)
	if output, e := command.CombinedOutput(); e != nil {
		t.Skipf("junction unavailable: %v %s", e, output)
	}
	defer os.Remove(junction)
	if e := validateDynamicPlainPath(filepath.Join(junction, "missing-tail")); e == nil {
		t.Fatal("junction accepted")
	}
}
