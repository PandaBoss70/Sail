package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAuditV2ServerDatePublishHoldsAppLockDuringRehash(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "src.part")
	f, _ := os.Create(src)
	buf := make([]byte, 1<<20)
	for i := range buf {
		buf[i] = byte(i * 7)
	}
	for i := 0; i < 1024; i++ {
		f.Write(buf)
	}
	f.Close()
	j := &Job{ID: "abc", Status: "downloading", PreserveServerDate: true, ServerDate: "Sun, 06 Nov 1994 08:49:37 GMT"}
	a.state.Jobs = []*Job{j}
	final := filepath.Join(dir, "final.bin")
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- a.publishFile(context.Background(), j, src, final) }()
	var worst time.Duration
	for {
		select {
		case e := <-done:
			t.Log("publish err:", e, "total", time.Since(start), "worst a.mu wait", worst)
			st, _ := os.Stat(final)
			if st != nil {
				t.Log("final mtime", st.ModTime().UTC(), "warning", j.ServerDateWarning)
			}
			return
		default:
		}
		t0 := time.Now()
		a.mu.Lock()
		a.mu.Unlock()
		if d := time.Since(t0); d > worst {
			worst = d
		}
		time.Sleep(2 * time.Millisecond)
	}
}
