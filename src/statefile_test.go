package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A state file that cannot be read must never stop Sail from opening. Before this, a half-written state.json made
// newApp return an error, main logged "startup failed" and called log.Fatal: the window never appeared.
func TestCorruptStateFileStartsWithDefaults(t *testing.T) {
	bad := map[string]string{
		"truncated":     `{"Jobs": [{"ID": "a"`,
		"empty":         "",
		"only spaces":   "   \n\t ",
		"array":         `[]`,
		"string":        `"not a state file"`,
		"number":        `42`,
		"null":          `null`,
		"nul bytes":     "\x00\x00\x00\x00",
		"garbage":       `<<<>>>`,
		"wrong members": `{"Jobs": "not a list"}`,
	}
	for name, content := range bad {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			logDir := t.TempDir()
			setAppLogDir(logDir)
			if e := os.WriteFile(filepath.Join(dir, "state.json"), []byte(content), 0600); e != nil {
				t.Fatal(e)
			}
			a, e := newApp(dir)
			if e != nil {
				t.Fatalf("a %s state file stopped Sail from starting: %v", name, e)
			}
			if a == nil || a.state.MaxConnections != 4 || a.state.Language != "en" {
				t.Fatalf("Sail did not start with default state: %+v", a.state)
			}
			if len(a.state.Jobs) != 0 {
				t.Fatalf("default state should hold no downloads, got %d", len(a.state.Jobs))
			}
			for _, q := range a.state.Queues {
				if q == nil {
					t.Fatal("the default queues hold an empty entry")
				}
			}
			copies, _ := filepath.Glob(filepath.Join(dir, "state.json.corrupt-*"))
			if len(copies) != 1 {
				t.Fatalf("the bad file was not kept as state.json.corrupt-<stamp>: %v", copies)
			}
			// The copy holds the original bytes, so nothing the user had is lost.
			if b, e := os.ReadFile(copies[0]); e != nil || string(b) != content {
				t.Fatalf("the kept copy does not hold the original file: %q", string(b))
			}
			// One clear line in the log names the file and where the copy went.
			log := readAppLog(logDir)
			if !strings.Contains(log, "state.json could not be read") || !strings.Contains(log, filepath.Base(copies[0])) {
				t.Fatalf("the log does not explain the bad state file: %s", log)
			}
		})
	}
}

// A healthy state file is loaded exactly as before: nothing is lost and no copy is made.
func TestHealthyStateFileIsKept(t *testing.T) {
	dir := t.TempDir()
	setAppLogDir(t.TempDir())
	st := State{Language: "ar", MaxConnections: 7, Folder: filepath.Join(dir, "downloads"), HideNotifications: true}
	st.Jobs = []*Job{{ID: "job1", URL: "https://example.com/a.bin", Name: "a.bin", Status: "downloading", Done: 10, Total: 20}}
	st.Queues = []*DownloadQueue{{ID: "q1", Name: "main"}}
	b, _ := json.Marshal(st)
	if e := os.WriteFile(filepath.Join(dir, "state.json"), b, 0600); e != nil {
		t.Fatal(e)
	}
	a, e := newApp(dir)
	if e != nil {
		t.Fatal(e)
	}
	if a.state.Language != "ar" || a.state.MaxConnections != 7 || !a.state.HideNotifications {
		t.Fatalf("the saved settings were not loaded: %+v", a.state)
	}
	if len(a.state.Jobs) != 1 || a.state.Jobs[0].ID != "job1" || a.state.Jobs[0].Done != 10 {
		t.Fatalf("the saved download was not loaded: %+v", a.state.Jobs)
	}
	// A download that was running when Sail stopped comes back paused, as it always did.
	if a.state.Jobs[0].Status != "paused" {
		t.Fatalf("a running download must come back paused, got %q", a.state.Jobs[0].Status)
	}
	if len(a.state.Queues) != 1 {
		t.Fatalf("the saved queue was not loaded: %+v", a.state.Queues)
	}
	if copies, _ := filepath.Glob(filepath.Join(dir, "state.json.corrupt-*")); len(copies) != 0 {
		t.Fatalf("a healthy file was moved aside: %v", copies)
	}
}

// A state file that parses but holds empty entries must not crash the list screens.
func TestStateFileWithEmptyEntries(t *testing.T) {
	dir := t.TempDir()
	setAppLogDir(t.TempDir())
	if e := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"Jobs":[null,{"ID":"ok"}],"Queues":[null]}`), 0600); e != nil {
		t.Fatal(e)
	}
	a, e := newApp(dir)
	if e != nil {
		t.Fatal(e)
	}
	if len(a.state.Jobs) != 1 || a.state.Jobs[0].ID != "ok" {
		t.Fatalf("the empty entries were not dropped: %+v", a.state.Jobs)
	}
	for _, q := range a.state.Queues {
		if q == nil {
			t.Fatalf("the empty queue entry was not dropped: %+v", a.state.Queues)
		}
	}
}

// A state file Sail has no permission to read is the same case: the program opens with default state.
func TestUnreadableStateFileStarts(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for the super user")
	}
	dir := t.TempDir()
	setAppLogDir(t.TempDir())
	path := filepath.Join(dir, "state.json")
	if e := os.WriteFile(path, []byte(`{"Language":"ar"}`), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(path, 0000); e != nil {
		t.Fatal(e)
	}
	defer os.Chmod(path, 0600)
	a, e := newApp(dir)
	if e != nil {
		t.Fatalf("an unreadable state file stopped Sail from starting: %v", e)
	}
	if a.state.Language != "en" {
		t.Fatalf("Sail did not fall back to default state: %+v", a.state)
	}
}

// Saving replaces the state file in one step and leaves no temporary file behind.
func TestStateSaveIsAtomic(t *testing.T) {
	dir := t.TempDir()
	setAppLogDir(t.TempDir())
	a, e := newApp(dir)
	if e != nil {
		t.Fatal(e)
	}
	a.state.Language = "de"
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	a.state.Language = "fr"
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(dir, "state.tmp")); !os.IsNotExist(e) {
		t.Fatalf("the temporary file was left behind: %v", e)
	}
	b, e := os.ReadFile(filepath.Join(dir, "state.json"))
	if e != nil {
		t.Fatal(e)
	}
	var got State
	if e := json.Unmarshal(b, &got); e != nil {
		t.Fatalf("the saved file is not valid JSON: %v", e)
	}
	if got.Language != "fr" {
		t.Fatalf("the last save did not win: %q", got.Language)
	}
}

// A save that cannot write leaves the previous file exactly as it was: a crash mid-save can never leave half a file.
func TestStateSaveFailureKeepsOldFile(t *testing.T) {
	dir := t.TempDir()
	setAppLogDir(t.TempDir())
	a, e := newApp(dir)
	if e != nil {
		t.Fatal(e)
	}
	a.state.Language = "de"
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	before, _ := os.ReadFile(filepath.Join(dir, "state.json"))
	// A folder where the temporary file goes makes the write fail at the first step.
	if e := os.Mkdir(filepath.Join(dir, "state.tmp"), 0700); e != nil {
		t.Fatal(e)
	}
	a.state.Language = "fr"
	if e := a.save(); e == nil {
		t.Fatal("the save reported success although it could not write")
	}
	after, _ := os.ReadFile(filepath.Join(dir, "state.json"))
	if string(before) != string(after) {
		t.Fatal("a failed save changed the state file")
	}
}

func TestWindowStateCorruptIsKeptAside(t *testing.T) {
	dir := t.TempDir()
	setAppLogDir(t.TempDir())
	if e := os.WriteFile(filepath.Join(dir, windowStateFile), []byte(`{"X":10,"Y":`), 0600); e != nil {
		t.Fatal(e)
	}
	if _, ok := loadSavedWindow(dir); ok {
		t.Fatal("a broken window file was accepted")
	}
	if copies, _ := filepath.Glob(filepath.Join(dir, windowStateFile+".corrupt-*")); len(copies) != 1 {
		t.Fatalf("the broken window file was not kept aside: %v", copies)
	}
	// A good file still round-trips exactly.
	if e := storeSavedWindow(dir, savedWindow{X: 5, Y: 6, Width: 900, Height: 700, Maximized: true}); e != nil {
		t.Fatal(e)
	}
	got, ok := loadSavedWindow(dir)
	if !ok || got != (savedWindow{X: 5, Y: 6, Width: 900, Height: 700, Maximized: true}) {
		t.Fatalf("the window placement did not round-trip: %+v %v", got, ok)
	}
}

// A broken connection file must not stop Sail: the program opens on a fresh port and private link.
func TestConnectionCorruptIsKeptAside(t *testing.T) {
	dir := t.TempDir()
	setAppLogDir(t.TempDir())
	if e := os.WriteFile(connectionFile(dir), []byte(`{"Token":"short","Port":`), 0600); e != nil {
		t.Fatal(e)
	}
	if c := loadSavedConnection(dir); c.Token != "" || c.Port != 0 {
		t.Fatalf("a broken connection file was used: %+v", c)
	}
	if copies, _ := filepath.Glob(connectionFile(dir) + ".corrupt-*"); len(copies) != 1 {
		t.Fatalf("the broken connection file was not kept aside: %v", copies)
	}
	ln, token, _, e := listenWithSavedConnection(dir, func() string { return randomID(24) })
	if e != nil {
		t.Fatalf("Sail could not start listening after a broken connection file: %v", e)
	}
	ln.Close()
	if !connectionTokenPattern.MatchString(token) {
		t.Fatalf("no fresh private link was made: %q", token)
	}
	// A connection file that parses but holds no usable link is replaced the same way.
	if e := os.WriteFile(connectionFile(dir), []byte(`{"Token":"","Port":0}`), 0600); e != nil {
		t.Fatal(e)
	}
	if c := loadSavedConnection(dir); c.Token != "" {
		t.Fatalf("an unusable connection file was used: %+v", c)
	}
	if copies, _ := filepath.Glob(connectionFile(dir) + ".corrupt-*"); len(copies) != 2 {
		t.Fatalf("the unusable connection file was not kept aside: %v", copies)
	}
}
