package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The release facts below were read from the provider's public release metadata and archive on 2026-11-25.
func TestM3u8dlProviderSelection(t *testing.T) {
	const good = "N_m3u8DL-RE_v0.6.0-beta_win-x64_20260629.zip"
	url := "https://github.com/nilaoda/N_m3u8DL-RE/releases/download/v0.6.0-beta/" + good
	digest := "sha256:3825fd42ee502f98a9378f6fdddb2f7822709f521806214f466db6935c950f1a"
	mk := func(name, u string) []toolProviderRelease {
		return []toolProviderRelease{{Tag: "v0.6.0-beta", Page: "p", Assets: []toolReleaseAsset{{Name: name, URL: u, Digest: digest, Size: 5477475}}}}
	}
	if r := selectToolReleases("m3u8dl", mk(good, url)); len(r) != 1 || r[0].Version != "v0.6.0-beta" {
		t.Fatal("real release not selected", r)
	}
	for _, name := range []string{"N_m3u8DL-RE_v0.6.0-beta_win-arm64_20260629.zip", "N_m3u8DL-RE_v0.6.0-beta_linux-x64_20260629.tar.gz", "N_m3u8DL-RE_v0.6.0-beta_win-x64_20260629.zip.exe", "x/N_m3u8DL-RE_v0.6.0-beta_win-x64_20260629.zip"} {
		if r := selectToolReleases("m3u8dl", mk(name, url)); len(r) != 0 {
			t.Fatal("wrong asset selected", name)
		}
	}
	if r := selectToolReleases("m3u8dl", mk(good, "https://github.com/other/repo/releases/download/v0.6.0-beta/"+good)); len(r) != 0 {
		t.Fatal("asset from another repository selected")
	}
	for _, tag := range []string{"v0.6.0-alpha", "0.6.0", "v0.6.0-beta; x", "v0.6-beta"} {
		if stableToolTag("m3u8dl", tag) {
			t.Fatal("tag accepted", tag)
		}
	}
	if !stableToolTag("m3u8dl", "v0.6.0") || !stableToolTag("m3u8dl", "v0.6.0-beta") {
		t.Fatal("expected tags refused")
	}
}

func TestM3u8dlPackageLayout(t *testing.T) {
	// The real archive holds one file, N_m3u8DL-RE.exe, at its root.
	p, h := packageFixture(t, map[string]string{"N_m3u8DL-RE.exe": "fake"})
	dest := filepath.Join(t.TempDir(), "stage")
	if e := stageToolPackage("m3u8dl", p, dest, h); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(dest, "n_m3u8dl-re.exe")); e != nil {
		t.Fatal("executable not staged", e)
	}
	for name, entries := range map[string]map[string]string{
		"missing exe": {"readme.txt": "x"},
		"nested":      {"sub/N_m3u8DL-RE.exe": "fake"},
		"extra dll":   {"N_m3u8DL-RE.exe": "fake", "evil.dll": "x"},
		"traversal":   {"../N_m3u8DL-RE.exe": "fake"},
	} {
		p, h := packageFixture(t, entries)
		d := filepath.Join(t.TempDir(), "stage")
		if stageToolPackage("m3u8dl", p, d, h) == nil {
			t.Fatal("accepted", name)
		}
	}
}

func TestM3u8dlManagedDirectoryAllowlist(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "n_m3u8dl-re.exe"), []byte("x"), 0700)
	os.WriteFile(filepath.Join(dir, "license"), []byte("MIT"), 0600)
	// The fake file is not a real PE image, so the executable check rejects it, but the file list must pass first.
	if e := validateManagedToolDirectory("m3u8dl", dir); e == nil || e.Error() == "Unexpected managed tool file" {
		t.Fatal("allowed names refused or fake executable accepted", e)
	}
	os.WriteFile(filepath.Join(dir, "extra.dll"), []byte("x"), 0600)
	if e := validateManagedToolDirectory("m3u8dl", dir); e == nil || e.Error() != "Unexpected managed tool file" {
		t.Fatal("unexpected file not refused by name", e)
	}
}
