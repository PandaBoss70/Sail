package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestPlanShrink(t *testing.T) {
	p, e := planShrink("video", 60, 10*1024*1024)
	if e != nil || p.Height != 720 || p.AudioKbps != 96 || p.VideoKbps < 1000 || p.VideoKbps > 1400 {
		t.Fatalf("10 MB for a minute: %+v %v", p, e)
	}
	if _, e := planShrink("video", 7200, 10*1024*1024); e == nil {
		t.Fatal("two hours in 10 MB must be refused")
	}
	if p, e := planShrink("audio", 600, 5*1024*1024); e != nil || p.AudioKbps < 32 || p.AudioKbps > 320 {
		t.Fatalf("%+v %v", p, e)
	}
	if _, e := planShrink("audio", 36000, 1024*1024); e == nil {
		t.Fatal("audio too small must be refused")
	}
	if _, e := planShrink("text", 1, 1<<20); e == nil {
		t.Fatal("unknown kind")
	}
	if mediaKind(".MP4") != "video" || mediaKind(".mp3") != "audio" || mediaKind(".png") != "image" || mediaKind(".zip") != "" {
		t.Fatal("kinds")
	}
}

func TestShrinkRunsAndRefusesLargerOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	a := testApp(t)
	tools := t.TempDir()
	os.WriteFile(filepath.Join(tools, "ffmpeg"), []byte("#!/bin/sh\nfor last; do :; done\nhead -c 500000 /dev/zero > \"$last\"\n"), 0o755)
	os.WriteFile(filepath.Join(tools, "ffprobe"), []byte("#!/bin/sh\necho 60\n"), 0o755)
	t.Setenv("SAIL_VIDEO_TOOLS", tools)
	folder := t.TempDir()
	os.WriteFile(filepath.Join(folder, "clip.mp4"), make([]byte, 8<<20), 0o600)
	j := &Job{ID: "s1", Name: "clip.mp4", Status: "complete", Folder: folder, QueueID: "main"}
	a.state.Jobs = append(a.state.Jobs, j)
	wait := func() string {
		for i := 0; i < 200; i++ {
			time.Sleep(50 * time.Millisecond)
			a.mu.Lock()
			r := j.ConvertResult
			a.mu.Unlock()
			if r != "running" {
				return r
			}
		}
		return "timeout"
	}
	a.mu.Lock()
	if a.startShrink("s1", 4) == nil {
		t.Fatal("must be refused while off")
	}
	a.state.ConvertEnabled = true
	if a.startShrink("s1", 9) == nil {
		t.Fatal("a file already under the limit must be refused")
	}
	if e := a.startShrink("s1", 4); e != nil {
		t.Fatal(e)
	}
	a.mu.Unlock()
	if r := wait(); r != "done" {
		t.Fatal(r)
	}
	a.mu.Lock()
	if j.ConvertName != "clip (small).mp4" {
		t.Fatal(j.ConvertName)
	}
	if st, e := os.Stat(filepath.Join(folder, "clip (small).mp4")); e != nil || st.Size() != 500000 {
		t.Fatal(e)
	}
	if st, _ := os.Stat(filepath.Join(folder, "clip.mp4")); st.Size() != 8<<20 {
		t.Fatal("source changed")
	}
	// A tool that cannot reach the limit leaves nothing behind.
	os.WriteFile(filepath.Join(tools, "ffmpeg"), []byte("#!/bin/sh\nfor last; do :; done\nhead -c 5000000 /dev/zero > \"$last\"\n"), 0o755)
	j.ConvertResult = ""
	if e := a.startShrink("s1", 4); e != nil {
		t.Fatal(e)
	}
	a.mu.Unlock()
	if r := wait(); r != "toosmall" {
		t.Fatal(r)
	}
	m, _ := filepath.Glob(filepath.Join(folder, ".sail-*"))
	if len(m) != 0 {
		t.Fatalf("temporary files left: %v", m)
	}
}
