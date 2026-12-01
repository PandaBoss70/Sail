package main

import (
	"bytes"
	"io"
	"path/filepath"
	"testing"
)

type slowReader struct {
	data  []byte
	chunk int
	hook  func()
}

func (s *slowReader) Read(b []byte) (int, error) {
	if len(s.data) == 0 {
		return 0, io.EOF
	}
	n := s.chunk
	if n > len(s.data) {
		n = len(s.data)
	}
	if n > len(b) {
		n = len(b)
	}
	copy(b, s.data[:n])
	s.data = s.data[n:]
	if s.hook != nil {
		s.hook()
	}
	return n, nil
}

// The progress view lists every tool (ffprobe with FFmpeg), counts bytes while a package is saved, and ends in done or failed.
func TestToolProgressCountsBytesAndStates(t *testing.T) {
	toolProgressBegin([]string{"yt-dlp", "ffmpeg"}, map[string]int64{"yt-dlp": 1000, "ffmpeg": 3000})
	v := toolProgressSnapshot()
	if !v.Active || len(v.Tools) != 3 || v.Total != 4000 || v.Tools[0].State != "waiting" || v.Tools[2].ID != "ffprobe" {
		t.Fatalf("start view wrong: %+v", v)
	}
	var seen []int64
	data := bytes.Repeat([]byte("x"), 1000)
	toolProgressSet("yt-dlp", "downloading")
	r := &slowReader{data: data, chunk: 250, hook: func() { seen = append(seen, toolProgressSnapshot().Done) }}
	if e := saveToolDownload(toolProgressReader{r, "yt-dlp"}, filepath.Join(t.TempDir(), "a.bin"), 1000); e != nil {
		t.Fatal(e)
	}
	if len(seen) < 4 || seen[1] != 250 || seen[2] != 500 || seen[3] != 750 {
		t.Fatalf("bytes were not counted step by step: %v", seen)
	}
	v = toolProgressSnapshot()
	if v.Tools[0].State != "checking" || v.Tools[0].Done != 1000 {
		t.Fatalf("a full download should be checking: %+v", v.Tools[0])
	}
	toolProgressSet("yt-dlp", "done")
	toolProgressAdd("ffmpeg", 1500)
	v = toolProgressSnapshot()
	if v.Tools[0].State != "done" || v.Tools[1].State != "downloading" || v.Tools[2].State != "downloading" || v.Done != 2500 {
		t.Fatalf("mid view wrong: %+v", v)
	}
	toolProgressEnd("Tools could not be installed")
	v = toolProgressSnapshot()
	if v.Active || v.Tools[0].State != "done" || v.Tools[1].State != "failed" || v.Error == "" {
		t.Fatalf("failed end wrong: %+v", v)
	}
	toolProgressBegin(nil, nil)
	if v = toolProgressSnapshot(); len(v.Tools) != 0 || v.Error != "" {
		t.Fatalf("new run must start clean: %+v", v)
	}
	toolProgressEnd("")
}
