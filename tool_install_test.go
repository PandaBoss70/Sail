package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestToolInstallFailureKeepsSelectionAndCleansStage(t *testing.T) {
	r, e := openToolRegistry(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	rel := ToolRelease{Version: "v2.9.8", URL: "https://github.com/denoland/deno/releases/download/v2.9.8/deno-x86_64-pc-windows-msvc.zip", SHA256: strings.Repeat("a", 64), Size: 10}
	for _, mode := range []string{"error", "invalid", "cancel"} {
		ctx, cancel := context.WithCancel(context.Background())
		_, e = r.installPackageWith(ctx, "deno", rel, func(_ context.Context, _ string, _ ToolRelease, _ string, dest string) error {
			os.Mkdir(dest, 0700)
			os.WriteFile(filepath.Join(dest, "deno.exe"), []byte("bad"), 0600)
			if mode == "cancel" {
				cancel()
			}
			if mode == "error" {
				return errors.New("controlled failure")
			}
			return nil
		})
		cancel()
		if e == nil {
			t.Fatal(mode, "accepted")
		}
		if len(r.selected) != 0 {
			t.Fatal("activated failed install")
		}
		entries, _ := os.ReadDir(filepath.Join(r.root, "packages", "deno"))
		if len(entries) != 0 {
			t.Fatal("stage leaked", entries)
		}
	}
}
func TestToolInstallRejectsParentSymlink(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("native reparse acceptance separate")
	}
	root := t.TempDir()
	elsewhere := t.TempDir()
	os.Symlink(elsewhere, filepath.Join(root, "packages"))
	r, _ := openToolRegistry(root)
	rel := ToolRelease{Version: "v2.9.8", URL: "https://github.com/denoland/deno/releases/download/v2.9.8/a.zip", SHA256: strings.Repeat("a", 64), Size: 10}
	called := false
	_, e := r.installPackageWith(context.Background(), "deno", rel, func(context.Context, string, ToolRelease, string, string) error { called = true; return nil })
	if e == nil || called {
		t.Fatal("symlink used")
	}
	entries, _ := os.ReadDir(elsewhere)
	if len(entries) != 0 {
		t.Fatal("wrote beyond root")
	}
}
