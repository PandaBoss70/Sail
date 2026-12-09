package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The log view has to show what the app logged even when the log file cannot be written, which is what a nearly full
// or failing disk does. Before this, a failed write returned silently and the log view showed an empty box.
func TestLogViewShowsLinesWhenTheFileCannotBeWritten(t *testing.T) {
	base := t.TempDir()
	blocker := filepath.Join(base, "not-a-folder")
	if e := os.WriteFile(blocker, []byte("x"), 0o644); e != nil {
		t.Fatal(e)
	}
	setAppLogDir(blocker)
	defer setAppLogDir("")
	sailLogC("TORRENT", "add refused: this line must reach the log view")
	text := readAppLog(blocker)
	if !strings.Contains(text, "this line must reach the log view") {
		t.Fatalf("the log view shows nothing when the file cannot be written: %q", text)
	}
	if !strings.Contains(text, "the log file could not be written") {
		t.Fatalf("the log view does not say why the file is missing: %q", text)
	}
}

// A refused add has to name the room it needs and the room the folder has, so a nearly full disk is actionable.
func TestSpaceRefusalNamesTheNumbers(t *testing.T) {
	dir := t.TempDir()
	msg := spaceRefusalMessage(dir, 2400<<20, errors.New("Not enough free space"))
	if !strings.Contains(msg, "2.3 GB") {
		t.Fatalf("the refusal does not say how much the files need: %q", msg)
	}
	if !strings.Contains(msg, "free") || !strings.Contains(msg, dir) {
		t.Fatalf("the refusal does not say which folder and what it has free: %q", msg)
	}
	if humanBytes(1536) != "1.5 KB" && humanBytes(1536) != "2 KB" {
		t.Fatalf("sizes are not readable: %q", humanBytes(1536))
	}
}

// Every confirm writes its own line, so an add that goes wrong leaves a trace in the log even when the window cannot
// show the reason.
func TestAddConfirmWritesItsStepsToTheLog(t *testing.T) {
	a := testApp(t)
	logDir := t.TempDir()
	setAppLogDir(logDir)
	defer setAppLogDir("")
	w := postTorrent(a, `{"Action":"add-confirm","Hash":"0123456789abcdef0123456789abcdef01234567","Dir":"relative-folder","Name":"x","Files":[{"Size":10,"Priority":"normal"}]}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "full folder path") {
		t.Fatalf("the window is not told why: %d %q", w.Code, w.Body.String())
	}
	log := readAppLog(logDir)
	if !strings.Contains(log, "add confirmed") {
		t.Fatalf("the confirm itself is not logged: %q", log)
	}
	if !strings.Contains(log, "add refused: the folder is not a full path") {
		t.Fatalf("the folder refusal is not logged: %q", log)
	}
}

// When the engine never came up, the add has to say so in plain words, not "torrent not ready", and a missing save
// folder has to keep its own sentence.
func TestEngineFailureKeepsItsReason(t *testing.T) {
	msg := torrentStartMessage(errors.New("the torrent engine is not running: listen tcp 0.0.0.0:52777: bind: address already in use"))
	if !strings.Contains(msg, "engine") || !strings.Contains(msg, "bind: address already in use") {
		t.Fatalf("the engine reason is replaced by a generic sentence: %q", msg)
	}
	e := &torrentEngine{}
	if err := e.Start("0123456789abcdef0123456789abcdef01234567", nil, ""); err == nil || !strings.Contains(err.Error(), "save folder") {
		t.Fatalf("an engine with no save folder answered %v", err)
	}
	if got := torrentStartMessage(errors.New("no save folder")); !strings.Contains(got, "download folder") {
		t.Fatalf("the missing folder sentence is not readable: %q", got)
	}
}
