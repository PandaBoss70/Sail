package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func packageFixture(t *testing.T, entries map[string]string) (string, string) {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, v := range entries {
		f, e := w.Create(n)
		if e != nil {
			t.Fatal(e)
		}
		f.Write([]byte(v))
	}
	w.Close()
	p := filepath.Join(t.TempDir(), "fixture.zip")
	os.WriteFile(p, b.Bytes(), 0600)
	return p, fmt.Sprintf("%x", sha256.Sum256(b.Bytes()))
}
func TestToolPackageExtractionAndRejection(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		entries  map[string]string
		ok       bool
	}{{"deno", "deno", map[string]string{"deno.exe": "fake"}, true}, {"bundle", "ffmpeg", map[string]string{"ffmpeg-9.1/bin/ffmpeg.exe": "fake", "ffmpeg-9.1/bin/ffprobe.exe": "fake", "ffmpeg-9.1/bin/avcodec-63.dll": "fake"}, true}, {"traversal", "deno", map[string]string{"../deno.exe": "fake"}, false}, {"windows traversal", "deno", map[string]string{"..\\deno.exe": "fake"}, false}, {"absolute", "deno", map[string]string{"/deno.exe": "fake"}, false}, {"drive", "deno", map[string]string{"C:/deno.exe": "fake"}, false}, {"duplicate", "deno", map[string]string{"a/deno.exe": "fake", "b/DENO.EXE": "fake"}, false}, {"incomplete", "ffmpeg", map[string]string{"ffmpeg.exe": "fake"}, false}} {
		t.Run(tc.name, func(t *testing.T) {
			p, h := packageFixture(t, tc.entries)
			dest := filepath.Join(t.TempDir(), "stage")
			e := stageToolPackage(tc.id, p, dest, h)
			if (e == nil) != tc.ok {
				t.Fatal(e)
			}
			if !tc.ok {
				if _, e = os.Stat(dest); !os.IsNotExist(e) {
					t.Fatal("failed package left stage")
				}
			}
		})
	}
	p, h := packageFixture(t, map[string]string{"deno.exe": "fake"})
	dest := filepath.Join(t.TempDir(), "stage")
	if e := stageToolPackage("deno", p, dest, h[:60]+"0000"); e == nil {
		t.Fatal("corrupt digest accepted")
	}
}
func TestToolPERejectsWrongPlatformBeforeProbe(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.exe")
	for _, b := range [][]byte{[]byte("not a binary"), make([]byte, 256)} {
		os.WriteFile(p, b, 0600)
		if validateToolPE(p) == nil {
			t.Fatal("invalid accepted")
		}
	}
	b := make([]byte, 256)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[60:], 64)
	copy(b[64:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[68:], 0x8664)
	binary.LittleEndian.PutUint16(b[88:], 0x20b)
	os.WriteFile(p, b, 0600)
	if e := validateToolPE(p); e == nil {
		t.Fatal("zero-section synthetic accepted")
	}
	binary.LittleEndian.PutUint16(b[68:], 0x14c)
	os.WriteFile(p, b, 0600)
	if validateToolPE(p) == nil {
		t.Fatal("x86 accepted")
	}
}
func TestToolPackageCancellationNoStage(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p, h := packageFixture(t, map[string]string{"deno.exe": "fake"})
	dest := filepath.Join(t.TempDir(), "stage")
	if stageToolPackageContext(ctx, "deno", p, dest, h) == nil {
		t.Fatal("cancel ignored")
	}
	if _, e := os.Stat(dest); !os.IsNotExist(e) {
		t.Fatal("cancel created stage")
	}
}
