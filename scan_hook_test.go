package main

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestScanArgumentsAndValidation(t *testing.T) {
	if got := splitScanArguments(`/scan "C:\a b\x" {file}`); !reflect.DeepEqual(got, []string{"/scan", `C:\a b\x`, "{file}"}) {
		t.Fatal(got)
	}
	if validateScanSettings(false, "", "") != nil {
		t.Fatal("off needs nothing")
	}
	for _, bad := range [][2]string{{"scan.exe", "{file}"}, {filepath.Join(t.TempDir(), "missing"), "{file}"}} {
		if validateScanSettings(true, bad[0], bad[1]) == nil {
			t.Fatal("accepted", bad)
		}
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "scan.sh")
	os.WriteFile(script, []byte("#!/bin/sh\n"), 0700)
	if validateScanSettings(true, script, "{file}") == nil {
		t.Fatal("scripts must be refused")
	}
	if runtime.GOOS == "windows" {
		return
	}
	tool := filepath.Join(dir, "scanner")
	os.WriteFile(tool, []byte("#!/bin/sh\n[ \"$2\" = \"bad.bin\" ] && exit 3\nexit 0\n"), 0700)
	if validateScanSettings(true, tool, "no placeholder") == nil {
		t.Fatal("placeholder required")
	}
	if validateScanSettings(true, tool, "--file {file}") != nil {
		t.Fatal("valid settings refused")
	}
	if r, c := scanProgram(tool, "--file {file}", filepath.Join(dir, "good.bin")); r != "clean" || c != 0 {
		t.Fatal(r, c)
	}
	if r, c := scanProgram(tool, "--file bad.bin", filepath.Join(dir, "x")); r != "problem" || c != 3 {
		t.Fatal(r, c)
	}
	if r, _ := scanProgram(filepath.Join(dir, "nothing"), "{file}", "x"); r != "error" {
		t.Fatal(r)
	}
}
