package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeZip(t *testing.T, files map[string]string) *zip.Reader {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, c := range files {
		f, _ := w.Create(n)
		f.Write([]byte(c))
	}
	w.Close()
	r, e := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if e != nil {
		t.Fatal(e)
	}
	return r
}

func TestEveryLanguageHasEveryText(t *testing.T) {
	if len(texts) != 11 {
		t.Fatalf("%d languages", len(texts))
	}
	for code, m := range texts {
		for _, k := range textKeys {
			if strings.TrimSpace(m[k]) == "" {
				t.Errorf("%s: %q missing", code, k)
			}
			if code != "en" && m[k] == texts["en"][k] {
				t.Errorf("%s: %q is still English", code, k)
			}
		}
		for _, k := range []string{"install", "done"} {
			if !strings.Contains(m[k], "{version}") {
				t.Errorf("%s: %q lost {version}", code, k)
			}
		}
		if !strings.Contains(m["install"], "{dir}") {
			t.Errorf("%s: install lost {dir}", code)
		}
	}
	if say("xx", "removed") != texts["en"]["removed"] {
		t.Fatal("unknown language must fall back to English")
	}
	for id, want := range map[uint16]string{0x0409: "en", 0x0401: "ar", 0x0407: "de", 0x040C: "fr", 0x0439: "hi", 0x0816: "pt", 0x0419: "ru", 0x0804: "zh-CN", 0x0C0A: "es", 0x080A: "es-419", 0x0411: "en"} {
		if got := langFromWindows(id); got != want {
			t.Errorf("%#x: %s want %s", id, got, want)
		}
	}
}

func TestExtractRefusesUnsafePaths(t *testing.T) {
	for _, bad := range []string{"Sail/../evil.exe", "Sail/a/../../x", "Sail/C:/x", "Sail/..", "Sail/a:b"} {
		_, e := extractPackage(makeZip(t, map[string]string{"Sail/Sail.exe": "x", bad: "y"}), t.TempDir())
		if e == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestExtractWritesPackageAndKeepsSailData(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "SailData"), 0755)
	os.WriteFile(filepath.Join(dir, "SailData", "state.json"), []byte("mine"), 0644)
	os.WriteFile(filepath.Join(dir, "Sail.exe"), []byte("old"), 0644)
	n, e := extractPackage(makeZip(t, map[string]string{
		"Sail-0.9.0-Portable/Sail.exe": "new", "Sail-0.9.0-Portable/Browser-Extension/manifest.json": "{}",
		"Sail-0.9.0-Portable/SailData/state.json": "overwrite attempt",
	}), dir)
	if e != nil || n != 2 {
		t.Fatalf("%d %v", n, e)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "Sail.exe")); string(b) != "new" {
		t.Fatal("Sail.exe not replaced")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "SailData", "state.json")); string(b) != "mine" {
		t.Fatal("SailData was touched")
	}
	if _, e := os.Stat(filepath.Join(dir, "Browser-Extension", "manifest.json")); e != nil {
		t.Fatal("extension missing")
	}
	if _, e := extractPackage(makeZip(t, map[string]string{"Sail-x/README.md": "r"}), t.TempDir()); e == nil {
		t.Fatal("a package without Sail.exe must be refused")
	}
	if _, e := extractPackage(makeZip(t, nil), t.TempDir()); e == nil {
		t.Fatal("empty package must be refused")
	}
}
