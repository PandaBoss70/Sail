package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A real headless capture: mpv writes a frame, we decode it to BGRA. Skipped unless a Linux mpv is available.
func TestMpvCaptureThumb(t *testing.T) {
	bin := os.Getenv("SAIL_TEST_MPV")
	if bin == "" {
		t.Skip("no test mpv (set SAIL_TEST_MPV)")
	}
	video := os.Getenv("SAIL_TEST_VIDEO")
	if video == "" {
		t.Skip("no test video (set SAIL_TEST_VIDEO)")
	}
	old := mpvThumbBin
	mpvThumbBin = func() string { return bin }
	defer func() { mpvThumbBin = old }()
	dir := t.TempDir()
	out, w, h, err := mpvCaptureThumb(video, dir)
	if err != nil {
		t.Fatal(err)
	}
	if w > thumbW || w == 0 || h == 0 {
		t.Fatalf("bad dims %dx%d", w, h)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != w*h*4 {
		t.Fatalf("bgra size %d, want %d", len(b), w*h*4)
	}
	// the frame is not a flat black image
	sum := 0
	for i := 0; i < len(b); i += 997 {
		sum += int(b[i])
	}
	if sum == 0 {
		t.Fatal("frame is all black")
	}
	m, err := os.ReadFile(filepath.Join(dir, "sail-thumb-"+filepath.Base(video)+".json"))
	if err != nil || len(m) == 0 {
		t.Fatalf("meta: %v", err)
	}
}

func TestWriteThumbMetaCall(t *testing.T) {
	dir := t.TempDir()
	if err := writeThumbMeta(dir, "/v/Ep 1.mkv", 560, 315); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sail-thumb-Ep 1.mkv.json")); err != nil {
		t.Fatal(err)
	}
}
