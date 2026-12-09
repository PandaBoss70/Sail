package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The real torrent that stopped his app from opening, over and over: twenty starts in a row with that exact file in
// the saved list. Each start must finish, keep the list, and never leave the window waiting.
func TestRestoreRealTriggerTorrentTwentyTimes(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "trigger-torrent.torrent"))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 1000 {
		t.Fatalf("the saved trigger torrent looks wrong: %d bytes", len(data))
	}
	for round := 0; round < 20; round++ {
		stateDir, saveDir, logDir := t.TempDir(), t.TempDir(), t.TempDir()
		setAppLogDir(logDir)
		writeSavedTorrent(t, stateDir, data, true, saveDir)
		e := &torrentEngine{dir: saveDir, stateDir: stateDir, local: true}
		done := make(chan struct{})
		go func() { e.Restore(); close(done) }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			e.Close()
			t.Fatalf("round %d: restoring the trigger torrent did not finish", round)
		}
		if n := len(e.List()); n != 1 {
			e.Close()
			t.Fatalf("round %d: the trigger torrent was not restored (%d in the list)", round, n)
		}
		e.Close()
		setAppLogDir("")
	}
}

// The state his log repeated: a web view creation that did not finish, over and over. Every round must end with a
// usable fresh profile folder and the old one moved aside, so a start cannot keep falling into the same dead folder.
func TestWebViewProfileRecoversRoundAfterRound(t *testing.T) {
	dir := t.TempDir()
	dataPath, startMarker := webViewProfilePaths(dir, "main")
	seen := map[string]bool{}
	for round := 0; round < 5; round++ {
		if e := os.MkdirAll(filepath.Join(dataPath, "Default"), 0o700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(dataPath, "Default", "Cookies"), []byte("x"), 0o600); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(startMarker, []byte("x"), 0o600); e != nil {
			t.Fatal(e)
		}
		if !retireWebViewProfile(dataPath, "WINDOW", "main window", 2*time.Second) {
			t.Fatalf("round %d: the profile folder could not be retired", round)
		}
		if _, e := os.Stat(dataPath); !os.IsNotExist(e) {
			t.Fatalf("round %d: the dead profile folder is still in place", round)
		}
		next := freshWebViewProfilePath(dataPath)
		if seen[next] {
			t.Fatalf("round %d: the same profile folder name came back: %s", round, next)
		}
		seen[next] = true
		// The window creates the folder it was given, which is what keeps the next round from picking it again.
		if e := os.MkdirAll(next, 0o700); e != nil {
			t.Fatal(e)
		}
	}
}

// Anything written to standard error, including a crash no recover can catch, has to reach the log file.
func TestStderrGoesToTheLog(t *testing.T) {
	logDir := t.TempDir()
	oldErr := os.Stderr
	captureStderr(logDir)
	defer func() { os.Stderr = oldErr; log.SetOutput(os.Stderr) }()
	os.Stderr.WriteString("panic: something the program does not own\n")
	if log := readAppLog(logDir); !strings.Contains(log, "something the program does not own") {
		t.Fatalf("a crash message on standard error never reached the log: %q", log)
	}
}
