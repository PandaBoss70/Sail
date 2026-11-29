package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestConvertArgsAndNames(t *testing.T) {
	got := strings.Join(convertArgs("mp3", "in.mp4", "out.mp3"), " ")
	if !strings.Contains(got, "-vn") || !strings.Contains(got, "libmp3lame") || !strings.HasSuffix(got, "out.mp3") {
		t.Fatal(got)
	}
	if validConvertTarget("exe") || !validConvertTarget("webm") {
		t.Fatal("target list")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.mp3"), []byte("x"), 0o600)
	if n := freeConvertName(dir, "a", "mp3"); n != "a (2).mp3" {
		t.Fatal(n)
	}
}

func TestConvertOffByDefaultAndRuns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	a := testApp(t)
	tools := t.TempDir()
	os.WriteFile(filepath.Join(tools, "ffmpeg"), []byte("#!/bin/sh\nfor last; do :; done\ncp \"$5\" \"$last\"\n"), 0o755)
	t.Setenv("SAIL_VIDEO_TOOLS", tools)
	folder := t.TempDir()
	os.WriteFile(filepath.Join(folder, "clip.mp4"), []byte("video-bytes"), 0o600)
	j := &Job{ID: "c1", Name: "clip.mp4", Status: "complete", Folder: folder, QueueID: "main"}
	a.state.Jobs = append(a.state.Jobs, j)
	a.mu.Lock()
	if a.startConvert("c1", "mp3") == nil {
		t.Fatal("conversion must be refused while the setting is off")
	}
	a.state.ConvertEnabled = true
	if a.startConvert("c1", "mp4") == nil {
		t.Fatal("same format must be refused")
	}
	if e := a.startConvert("c1", "mp3"); e != nil {
		t.Fatal(e)
	}
	a.mu.Unlock()
	for i := 0; i < 100; i++ {
		time.Sleep(50 * time.Millisecond)
		a.mu.Lock()
		r := j.ConvertResult
		a.mu.Unlock()
		if r != "running" {
			break
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if j.ConvertResult != "done" || j.ConvertName != "clip.mp3" {
		t.Fatalf("%q %q", j.ConvertResult, j.ConvertName)
	}
	if b, _ := os.ReadFile(filepath.Join(folder, "clip.mp4")); string(b) != "video-bytes" {
		t.Fatal("source changed")
	}
	if _, e := os.Stat(filepath.Join(folder, "clip.mp3")); e != nil {
		t.Fatal(e)
	}
}
