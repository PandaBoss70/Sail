package main

import (
	"strings"
	"testing"
	"time"
)

func TestPageWatchdogDecision(t *testing.T) {
	now := time.Now()
	quiet := 30 * time.Second
	cases := []struct {
		name   string
		window uintptr
		last   time.Time
		want   bool
	}{
		{"no window yet", 0, now.Add(-time.Minute), false},
		{"page talking", 42, now.Add(-2 * time.Second), false},
		{"page silent too long", 42, now.Add(-31 * time.Second), true},
		{"never seen", 42, time.Time{}, false},
	}
	for _, c := range cases {
		if got := pageLooksDead(c.window, c.last, now, quiet); got != c.want {
			t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// A panic inside a job goroutine must be written down and must not end the process.
func TestSafeGoRecoversAndLogs(t *testing.T) {
	logDir := t.TempDir()
	setAppLogDir(logDir)
	defer setAppLogDir("")
	done := make(chan struct{})
	safeGo("a test job", func() {
		defer close(done)
		panic("index out of range [3] with length 3")
	})
	<-done
	time.Sleep(100 * time.Millisecond)
	log := readAppLog(logDir)
	if !strings.Contains(log, "a test job stopped by a panic") || !strings.Contains(log, "index out of range") {
		t.Fatalf("a panic in a goroutine left no trace: %q", log)
	}
}
