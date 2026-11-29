package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestPackFile(t *testing.T) {
	d := t.TempDir()
	src := filepath.Join(d, "report.txt")
	data := bytes.Repeat([]byte("sail "), 5000)
	os.WriteFile(src, data, 0600)
	out, e := packFile(src)
	if e != nil || filepath.Base(out) != "report.zip" {
		t.Fatal(out, e)
	}
	out2, e := packFile(src)
	if e != nil || filepath.Base(out2) != "report (2).zip" {
		t.Fatal(out2, e)
	}
	zr, e := zip.OpenReader(out)
	if e != nil || len(zr.File) != 1 || zr.File[0].Name != "report.txt" || zr.File[0].Method != zip.Deflate {
		t.Fatal("zip", e)
	}
	rc, _ := zr.File[0].Open()
	got, _ := io.ReadAll(rc)
	rc.Close()
	zr.Close()
	if !bytes.Equal(got, data) {
		t.Fatal("content differs")
	}
	if b, _ := os.ReadFile(src); !bytes.Equal(b, data) {
		t.Fatal("original changed")
	}
	mp := filepath.Join(d, "clip.mp4")
	os.WriteFile(mp, data, 0600)
	o3, _ := packFile(mp)
	z3, _ := zip.OpenReader(o3)
	if z3.File[0].Method != zip.Store {
		t.Fatal("mp4 should be stored")
	}
	z3.Close()
	if m, _ := filepath.Glob(filepath.Join(d, "*.sail-tmp")); len(m) != 0 {
		t.Fatal("temp left", m)
	}
}
