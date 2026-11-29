package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagedReceiptBindsPackageIdentityAndFiles(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "deno.exe"), []byte("controlled bytes"), 0700)
	r := ToolRelease{Version: "v2.9.8", Asset: "deno-x86_64-pc-windows-msvc.zip", URL: "https://github.com/denoland/deno/releases/download/v2.9.8/deno-x86_64-pc-windows-msvc.zip", SHA256: strings.Repeat("a", 64)}
	if e := writeToolPackageReceipt("deno", r, dir); e != nil {
		t.Fatal(e)
	}
	if e := verifyToolPackageReceipt("deno", r.SHA256, dir); e != nil {
		t.Fatal(e)
	}
	if verifyToolPackageReceipt("deno", strings.Repeat("b", 64), dir) == nil {
		t.Fatal("arbitrary directory accepted")
	}
	os.WriteFile(filepath.Join(dir, "deno.exe"), []byte("changed"), 0700)
	if verifyToolPackageReceipt("deno", r.SHA256, dir) == nil {
		t.Fatal("content mutation accepted")
	}
}
