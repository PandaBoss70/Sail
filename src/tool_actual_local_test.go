package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestActualDownloadedProviderPackageValidation(t *testing.T) {
	root := os.Getenv("SAIL_PROVIDER_FIXTURES")
	if root == "" {
		t.Skip("optional provider archive fixtures")
	}
	for _, tc := range []struct{ id, name, hash string }{{"deno", "deno-x86_64-pc-windows-msvc.zip", "cba84b26e0df5ae7f74fc66b86a95b866872a86292ebd84fa1e959927edd93bf"}, {"ffmpeg", "ffmpeg-9.1-full_build-shared.zip", ""}} {
		if tc.id == "ffmpeg" {
			tc.hash = os.Getenv("SAIL_FFMPEG_FIXTURE_HASH")
		}
		dest := filepath.Join(t.TempDir(), "stage")
		if e := stageToolPackage(tc.id, filepath.Join(root, tc.name), dest, tc.hash); e != nil {
			t.Fatal(tc.id, e)
		}
		names := []string{"deno.exe"}
		if tc.id == "ffmpeg" {
			names = []string{"ffmpeg.exe", "ffprobe.exe"}
			if _, e := os.Stat(filepath.Join(dest, "license")); e != nil {
				t.Fatal("license not retained")
			}
		}
		if e := validateManagedToolDirectory(tc.id, dest); e != nil {
			t.Fatal(e)
		}
		for _, n := range names {
			if e := validateToolPE(filepath.Join(dest, n)); e != nil {
				t.Fatal(n, e)
			}
		}
	}
}
