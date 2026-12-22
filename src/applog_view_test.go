package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The Developer Log view showed nothing while sail.log on disk was full. These tests pin the whole
// path the view uses: the endpoint, the tail it returns, masking on the way out, and the page code
// that asks for it.

func writeLogLines(t *testing.T, dir, name string, first, count int) {
	t.Helper()
	var b strings.Builder
	for i := first; i < first+count; i++ {
		fmt.Fprintf(&b, "2026-12-20 20:00:00.000 [main] [APP] line %d %s\n", i, strings.Repeat("x", 80))
	}
	if e := os.WriteFile(filepath.Join(dir, name), []byte(b.String()), 0600); e != nil {
		t.Fatal(e)
	}
}

func TestAppLogTailShowsNewestLinesOnly(t *testing.T) {
	dir := t.TempDir()
	writeLogLines(t, dir, appLogName+".1", 0, 2000)
	writeLogLines(t, dir, appLogName, 2000, 3000)
	text, truncated := readAppLogTail(dir)
	if !truncated {
		t.Fatal("a log longer than the view must say it was truncated")
	}
	if !strings.Contains(text, "line 4999") {
		t.Fatalf("tail lost the newest line:\n%.400s", text)
	}
	if strings.Contains(text, "line 0 ") || strings.Contains(text, "line 2000 ") {
		t.Fatal("tail carried old lines the view does not need")
	}
	if n := strings.Count(text, "\n"); n > appLogViewLines+1 {
		t.Fatalf("tail has %d lines, want at most %d plus the notice", n, appLogViewLines)
	}
	if len(text) > appLogViewBytes+4096 {
		t.Fatalf("tail is %d bytes, want bounded near %d", len(text), appLogViewBytes)
	}
	// Copy log still gets everything.
	full := readAppLog(dir)
	if !strings.Contains(full, "line 0 ") || !strings.Contains(full, "line 4999") {
		t.Fatal("the full log lost lines")
	}
}

func TestAppLogTailUsesPreviousFileAfterRotation(t *testing.T) {
	dir := t.TempDir()
	writeLogLines(t, dir, appLogName+".1", 0, 100)
	writeLogLines(t, dir, appLogName, 100, 5)
	text, _ := readAppLogTail(dir)
	if !strings.Contains(text, "line 0 ") || !strings.Contains(text, "line 104") {
		t.Fatalf("tail after rotation lost history or the newest line:\n%.400s", text)
	}
}

func TestAppLogNeverReturnsEmpty(t *testing.T) {
	dir := t.TempDir()
	if text, _ := readAppLogTail(dir); strings.TrimSpace(text) == "" || !strings.Contains(text, appLogName) {
		t.Fatalf("missing log file must explain itself, got %q", text)
	}
	if e := os.WriteFile(filepath.Join(dir, appLogName), nil, 0600); e != nil {
		t.Fatal(e)
	}
	if text := readAppLog(dir); strings.TrimSpace(text) == "" {
		t.Fatal("empty log file must not return empty text")
	}
}

func TestAppLogMasksAndCleansOnRead(t *testing.T) {
	dir := t.TempDir()
	token := strings.Repeat("ab12", 12)
	raw := "panic at http://127.0.0.1:47720/" + token + "/state password=hunter2\n" +
		"download https://cdn.example.com/file.mp4?(query hidden) failed\n" +
		"bad bytes \xff\xfe and a nul \x00 here\n"
	if e := os.WriteFile(filepath.Join(dir, appLogName), []byte(raw), 0600); e != nil {
		t.Fatal(e)
	}
	text := readAppLog(dir)
	for _, bad := range []string{token, "hunter2", "\x00"} {
		if strings.Contains(text, bad) {
			t.Fatalf("log view leaks %q:\n%s", bad, text)
		}
	}
	if strings.Count(text, "(query hidden)") != 1 {
		t.Fatalf("already-hidden query was masked again:\n%s", text)
	}
	if !strings.Contains(text, "bad bytes") {
		t.Fatalf("cleaning dropped the line:\n%s", text)
	}
}

func TestAppLogDirForFallsBackToTheFolderBeingWritten(t *testing.T) {
	empty, live := t.TempDir(), t.TempDir()
	writeLogLines(t, live, appLogName, 0, 3)
	setAppLogDir(live)
	defer setAppLogDir("")
	if got := appLogDirFor(empty); got != live {
		t.Fatalf("appLogDirFor = %q, want the folder with the log %q", got, live)
	}
	writeLogLines(t, empty, appLogName, 0, 1)
	if got := appLogDirFor(empty); got != empty {
		t.Fatalf("appLogDirFor = %q, want the app folder once it has a log", got)
	}
}

func TestAppLogEndpointTailAndAuth(t *testing.T) {
	dir := t.TempDir()
	writeLogLines(t, dir, appLogName, 0, 3000)
	setAppLogDir(dir)
	defer setAppLogDir("")
	token := strings.Repeat("a", 48)
	a := &App{dir: dir, token: token, host: "127.0.0.1:47720"}

	get := func(path string, sailHeader bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://127.0.0.1:47720"+path, nil)
		if sailHeader {
			r.Header.Set("X-Sail", "1")
		}
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w
	}

	w := get("/"+token+"/app-log?tail=1", true)
	if w.Code != 200 {
		t.Fatalf("app-log tail status %d: %s", w.Code, w.Body.String())
	}
	var reply struct {
		Text      string
		Path      string
		Truncated bool
		Lines     int
	}
	if e := json.Unmarshal(w.Body.Bytes(), &reply); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(reply.Text, "line 2999") || !reply.Truncated || reply.Lines == 0 {
		t.Fatalf("tail reply wrong: truncated=%v lines=%d text=%.200q", reply.Truncated, reply.Lines, reply.Text)
	}
	if reply.Path != filepath.Join(dir, appLogName) {
		t.Fatalf("path %q", reply.Path)
	}
	if w := get("/"+token+"/app-log?tail=1", false); w.Code != 403 {
		t.Fatalf("app-log without the Sail header: status %d, want 403", w.Code)
	}

	// A refused old link is recorded as stale even without an extension Origin, so the Browser
	// connection tab can say the link is old instead of only "not connected".
	extActivity.mu.Lock()
	extActivity.staleSeen, extActivity.staleTry = time.Time{}, 0
	extActivity.mu.Unlock()
	if w := get("/"+strings.Repeat("b", 48)+"/state", true); w.Code != 404 {
		t.Fatalf("wrong token status %d, want 404", w.Code)
	}
	extActivity.mu.Lock()
	stale := extActivity.staleTry
	extActivity.mu.Unlock()
	if stale != 1 {
		t.Fatalf("wrong-token state request recorded %d stale tries, want 1", stale)
	}
}

func TestWrongTokenLogIsThrottled(t *testing.T) {
	wrongTokenLog.Lock()
	wrongTokenLog.last, wrongTokenLog.suppressed = time.Time{}, 0
	wrongTokenLog.Unlock()
	now := time.Now()
	if due, _ := wrongTokenLogDue(now); !due {
		t.Fatal("first refused request must be logged")
	}
	for i := 0; i < 3; i++ {
		if due, _ := wrongTokenLogDue(now.Add(time.Second)); due {
			t.Fatal("repeated refused requests must not each be logged")
		}
	}
	due, suppressed := wrongTokenLogDue(now.Add(2 * time.Minute))
	if !due || suppressed != 3 {
		t.Fatalf("after a minute: due=%v suppressed=%d, want true and 3", due, suppressed)
	}
	if !wrongTokenPath("/" + strings.Repeat("c", 48) + "/state") {
		t.Fatal("token-shaped path not recognised")
	}
	if wrongTokenPath("/sail-hello") || wrongTokenPath("/state") {
		t.Fatal("ordinary path mistaken for a saved link")
	}
}

func TestDeveloperLogPageLoadsTheTailWhenOpened(t *testing.T) {
	js, e := os.ReadFile("app.js")
	if e != nil {
		t.Fatal(e)
	}
	for _, want := range []string{"api('app-log?tail=1')", "el('logDetails')", "addEventListener('toggle'"} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("app.js does not carry %q, so Show log can open on an empty box", want)
		}
	}
	page, e := os.ReadFile("ui.html")
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(page), `id="logDetails"`) || !strings.Contains(string(page), `id="logView"`) {
		t.Fatal("ui.html lost the log details or view element")
	}
}

func TestExtensionLocaleStopsPollingARefusedLink(t *testing.T) {
	node, e := exec.LookPath("node")
	if e != nil {
		t.Skip("needs node")
	}
	if out, e := exec.Command(node, "locale_refused_link_test.cjs").CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
}
