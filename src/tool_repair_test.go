package main

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A minimal valid Windows x64 executable header with one section, enough to pass the package check.
func testPE64() []byte {
	b := make([]byte, 512)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[60:], 64)
	copy(b[64:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[68:], 0x8664)
	binary.LittleEndian.PutUint16(b[70:], 1)
	binary.LittleEndian.PutUint16(b[84:], 240)
	binary.LittleEndian.PutUint16(b[86:], 0x0002)
	binary.LittleEndian.PutUint16(b[88:], 0x20b)
	binary.LittleEndian.PutUint32(b[88+108:], 16)
	copy(b[328:], ".text")
	return b
}

func installTestDeno(t *testing.T, r *ToolRegistry, rel ToolRelease) string {
	t.Helper()
	id, e := r.installPackageWith(context.Background(), "deno", rel, func(_ context.Context, _ string, rl ToolRelease, _ string, dest string) error {
		if e := os.Mkdir(dest, 0700); e != nil {
			return e
		}
		if e := os.WriteFile(filepath.Join(dest, "deno.exe"), testPE64(), 0600); e != nil {
			return e
		}
		return writeToolPackageReceipt("deno", rl, dest)
	})
	if e != nil {
		t.Fatal(e)
	}
	return id
}

func TestDamagedToolPackageIsReportedAndRepaired(t *testing.T) {
	r, e := openToolRegistry(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	rel := ToolRelease{Version: "v2.9.8", Asset: "deno.zip", URL: "https://github.com/denoland/deno/releases/download/v2.9.8/deno-x86_64-pc-windows-msvc.zip", SHA256: strings.Repeat("b", 64), Size: 10}
	id := installTestDeno(t, r, rel)
	sel := ManagedToolSelection{"deno": id}
	if d := damagedManagedGroups(r, sel); d["deno"] {
		t.Fatal("a good package was reported damaged")
	}
	dir := filepath.Join(r.root, "packages", "deno", id)
	// The user deletes the tool file.
	if e := os.Remove(filepath.Join(dir, "deno.exe")); e != nil {
		t.Fatal(e)
	}
	if d := damagedManagedGroups(r, sel); !d["deno"] {
		t.Fatal("a package with a deleted file was not reported")
	}
	statuses := []ToolStatus{{ID: "yt-dlp", Version: "1"}, {ID: "ffmpeg", Version: "2"}, {ID: "ffprobe", Version: "2"}, {ID: "deno", Version: "3"}}
	markDamagedToolStatuses(statuses, map[string]bool{"deno": true, "ffmpeg": true})
	if statuses[0].Error != "" || statuses[0].Version == "" {
		t.Fatal("a good tool was changed")
	}
	for _, i := range []int{1, 2, 3} {
		if statuses[i].Error != "Missing or damaged" || statuses[i].Version != "" {
			t.Fatal("damaged tool not marked", statuses[i])
		}
	}
	// Reinstalling the same release replaces the damaged folder instead of failing, and keeps the old one aside.
	id2 := installTestDeno(t, r, rel)
	if id2 != id {
		t.Fatal("package id changed")
	}
	if d := damagedManagedGroups(r, sel); d["deno"] {
		t.Fatal("repair left the package damaged")
	}
	if _, e := os.Stat(filepath.Join(dir, "deno.exe")); e != nil {
		t.Fatal("tool file not restored", e)
	}
	entries, _ := os.ReadDir(filepath.Join(r.root, "packages", "deno"))
	aside := 0
	for _, en := range entries {
		if strings.HasPrefix(en.Name(), ".damaged-") {
			aside++
		}
	}
	if aside != 1 {
		t.Fatal("damaged folder not kept aside", aside)
	}
	if len(r.retained("deno")) != 1 {
		t.Fatal("aside folder must not count as an installed release")
	}
}

func TestMissingPackageFolderIsDamaged(t *testing.T) {
	r, _ := openToolRegistry(t.TempDir())
	sel := ManagedToolSelection{"yt-dlp": strings.Repeat("c", 64)}
	if !damagedManagedGroups(r, sel)["yt-dlp"] {
		t.Fatal("a selected package whose folder is gone was not reported")
	}
}
