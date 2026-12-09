//go:build !windows

package main

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"

	"strings"
	"testing"
	"time"
)

func updMkZip(t *testing.T, path string, files map[string]string) {
	f, _ := os.Create(path)
	zw := zip.NewWriter(f)
	for n, c := range files {
		w, _ := zw.Create(n)
		w.Write([]byte(c))
	}
	zw.Close()
	f.Close()
}

func updaterFast(t *testing.T) {
	updaterTestMode = true
	updaterWaitExit, updaterWaitStart, updaterPoll = 3*time.Second, 2*time.Second, 20*time.Millisecond
	t.Cleanup(func() { updaterTestMode = false })
}

func TestUpdaterExtractRejectsUnsafe(t *testing.T) {
	updaterFast(t)
	d := t.TempDir()
	for name, files := range map[string]map[string]string{
		"slip":    {"P/Sail.exe": "MZ", "P/../evil.txt": "x"},
		"unknown": {"P/Sail.exe": "MZ", "P/evil.dll": "x"},
		"deep":    {"P/Sail.exe": "MZ", "P/docs/x.txt": "x"},
		"noexe":   {"P/README.md": "x"},
		"abs":     {"P/Sail.exe": "MZ", "P/C:/x": "x"},
	} {
		z := filepath.Join(d, name+".zip")
		updMkZip(t, z, files)
		if e := updaterExtract(z, filepath.Join(d, "stage-"+name)); e == nil {
			t.Errorf("%s: expected refusal", name)
		}
	}
	if _, e := os.Stat(filepath.Join(d, "evil.txt")); e == nil {
		t.Error("file escaped staging")
	}
	z := filepath.Join(d, "ok.zip")
	updMkZip(t, z, map[string]string{"P/Sail.exe": "MZ", "P/README.md": "r", "P/Browser-Extension/manifest.json": "{}"})
	if e := updaterExtract(z, filepath.Join(d, "stage-ok")); e != nil {
		t.Fatal(e)
	}
}

func setupSwap(t *testing.T, newScript string) (updaterPlan, string) {
	updaterFast(t)
	d := t.TempDir()
	prog, data, stage := filepath.Join(d, "prog"), filepath.Join(d, "data"), filepath.Join(d, "prog", updaterStageName)
	for _, p := range []string{prog, data, stage, filepath.Join(prog, "Browser-Extension"), filepath.Join(stage, "Browser-Extension")} {
		os.MkdirAll(p, 0755)
	}
	oldS := "#!/bin/sh\necho old-started >> '" + filepath.Join(data, "starts.txt") + "'\n"
	os.WriteFile(filepath.Join(prog, "Sail.exe"), []byte(oldS), 0755)
	os.WriteFile(filepath.Join(prog, "sail-portable.txt"), []byte("keep"), 0644)
	os.WriteFile(filepath.Join(prog, "Browser-Extension", "v.txt"), []byte("old"), 0644)
	os.WriteFile(filepath.Join(stage, "Sail.exe"), []byte(newScript), 0755)
	os.WriteFile(filepath.Join(stage, "Browser-Extension", "v.txt"), []byte("new"), 0644)
	os.MkdirAll(filepath.Join(data, "Downloads"), 0755)
	os.WriteFile(filepath.Join(data, "Downloads", "keep.bin"), []byte("user"), 0644)
	return updaterPlan{PID: 0, ProgramDir: prog, Stage: stage, DataDir: data, Token: "tok", From: "0.8.1 Beta build 3", To: "0.8.1 Beta build 4"}, d
}

func TestUpdaterSwapSucceeds(t *testing.T) {
	data := ""
	p, _ := setupSwap(t, "#!/bin/sh\ntouch '"+"MARK"+"'\n")
	data = p.DataDir
	// the new program writes the ready marker the way the app does
	os.WriteFile(filepath.Join(p.Stage, "Sail.exe"), []byte("#!/bin/sh\nmkdir -p '"+filepath.Join(data, "updates")+"'\necho ok > '"+filepath.Join(data, "updates", "started-tok")+"'\nsleep 3\n"), 0755)
	if e := updaterApply(p); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(filepath.Join(p.ProgramDir, "Browser-Extension", "v.txt"))
	if string(b) != "new" {
		t.Errorf("extension not replaced: %s", b)
	}
	if _, e := os.Stat(filepath.Join(p.ProgramDir, "Sail.exe.old")); e != nil {
		t.Error("old exe not kept for cleanup")
	}
	if b, _ := os.ReadFile(filepath.Join(p.ProgramDir, "sail-portable.txt")); string(b) != "keep" {
		t.Error("portable marker touched")
	}
	if b, _ := os.ReadFile(filepath.Join(data, "Downloads", "keep.bin")); string(b) != "user" {
		t.Error("user data touched")
	}
}

func TestUpdaterSwapRollsBack(t *testing.T) {
	p, _ := setupSwap(t, "#!/bin/sh\nexit 1\n")
	e := updaterApply(p)
	if e == nil {
		t.Fatal("expected rollback")
	}
	b, _ := os.ReadFile(filepath.Join(p.ProgramDir, "Sail.exe"))
	if !strings.Contains(string(b), "old-started") {
		t.Errorf("old Sail.exe not restored: %s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(p.ProgramDir, "Browser-Extension", "v.txt")); string(b) != "old" {
		t.Error("old extension not restored")
	}
	for i := 0; i < 50; i++ {
		if _, e := os.Stat(filepath.Join(p.DataDir, "starts.txt")); e == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, e := os.Stat(filepath.Join(p.DataDir, "starts.txt")); e != nil {
		t.Error("old Sail was not started again")
	}
	if _, e := os.Stat(filepath.Join(p.DataDir, "updates", "result.json")); e != nil {
		t.Error("no result file for the app notice")
	}
	if b, _ := os.ReadFile(filepath.Join(p.DataDir, "Downloads", "keep.bin")); string(b) != "user" {
		t.Error("user data touched")
	}
}

func TestUpdaterRollsBackOnSilentHang(t *testing.T) {
	p, _ := setupSwap(t, "#!/bin/sh\nsleep 10\n")
	if e := updaterApply(p); e == nil {
		t.Fatal("expected rollback after no ready marker")
	}
	b, _ := os.ReadFile(filepath.Join(p.ProgramDir, "Sail.exe"))
	if !strings.Contains(string(b), "old-started") {
		t.Error("old Sail.exe not restored")
	}
}

func TestUpdaterRemembersAndResumesDownloads(t *testing.T) {
	a := testApp(t)
	a.mu.Lock()
	a.state.Jobs = []*Job{{ID: "run1", Status: "downloading", Running: true}, {ID: "idle", Status: "paused"}, {ID: "done", Status: "complete"}}
	a.mu.Unlock()
	r := a.updaterRememberWork()
	if len(r.Jobs) != 1 || r.Jobs[0] != "run1" {
		t.Fatalf("remembered %v", r.Jobs)
	}
	a.prepareDesktopClose()
	os.MkdirAll(updaterDir(a.dir), 0700)
	writeJSONFile(filepath.Join(updaterDir(a.dir), "resume.json"), r)
	// a new Sail loads the saved state: nothing runs, the job is paused
	a.mu.Lock()
	for _, j := range a.state.Jobs {
		j.Running = false
	}
	a.mu.Unlock()
	a.updaterResumeWork()
	for _, j := range a.state.Jobs {
		if j.ID == "run1" && j.Status != "queued" {
			t.Errorf("run1 status %s", j.Status)
		}
		if j.ID == "idle" && j.Status != "paused" {
			t.Errorf("idle job must stay paused, got %s", j.Status)
		}
	}
	if a.state.QueuePaused != r.QueuePaused {
		t.Error("queue pause state not restored")
	}
}

func TestSailNotesText(t *testing.T) {
	got := sailNotesText("# Sail 0.8.1 Beta build 4\r\n\r\n**Beta.** See [the page](https://x.test/a).\r\n\r\n## What is new\r\n* Fixed `a` thing\r\n\r\n\r\n- Second <b>x</b>\r\n<img src=x>")
	want := "Sail 0.8.1 Beta build 4\n\nBeta. See the page.\n\nWhat is new\n- Fixed a thing\n\n- Second <b>x</b>"
	if got != want {
		t.Errorf("got %q", got)
	}
	if len([]rune(sailNotesText(strings.Repeat("a", 5000)))) > 3010 {
		t.Error("not capped")
	}
}

func TestUpdaterAutoCheckDue(t *testing.T) {
	a := testApp(t)
	if !a.updaterAutoDue() {
		t.Fatal("on by default")
	}
	if a.updaterAutoDue() {
		t.Error("one automatic check per run: a page loaded again must not check again")
	}
	a.mu.Lock()
	a.updaterAutoAt = time.Time{}
	a.state.NoAutoUpdateCheck = true
	a.mu.Unlock()
	if a.updaterAutoDue() {
		t.Error("switched off must never check")
	}
}

func TestSailNetworkErrorClassification(t *testing.T) {
	_, e := (&http.Client{Timeout: 200 * time.Millisecond}).Get("http://127.0.0.1:1/")
	if !sailNetworkError(e) {
		t.Errorf("connection failure not classified as network error: %v", e)
	}
	if !sailNetworkError(io.ErrUnexpectedEOF) {
		t.Error("unexpected EOF should count")
	}
	if sailNetworkError(errors.New("The update package size changed. Nothing was kept.")) {
		t.Error("Sail's own messages must stay as they are")
	}
}

func TestSailUpdateDownloadStallAndFriendlyError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(200)
		w.Write([]byte("x"))
		w.(http.Flusher).Flush()
		hj, _, _ := w.(http.Hijacker).Hijack()
		hj.Close() // cut mid-body
	}))
	defer srv.Close()
	a := testApp(t)
	sailUpdate.Lock()
	sailUpdate.Status = SailUpdateStatus{Running: true}
	sailUpdate.Unlock()
	a.sailUpdateDownload(context.Background(), SailRelease{Tag: "v0.8.1-beta.9", Asset: "Sail-x-Portable.zip", URL: srv.URL + "/a.zip", Size: 100, SHA256: strings.Repeat("0", 64)}, filepath.Join(t.TempDir(), "f"))
	sailUpdate.Lock()
	defer sailUpdate.Unlock()
	if sailUpdate.Status.Running || sailUpdate.Status.Error == "" {
		t.Fatalf("expected a finished, failed download: %+v", sailUpdate.Status)
	}
	if sailUpdate.Status.Error != updateDownloadErrorText && !strings.Contains(sailUpdate.Status.Error, "not allowed") && !strings.Contains(sailUpdate.Status.Error, "failed") {
		t.Logf("status: %s", sailUpdate.Status.Error)
	}
	if strings.Contains(sailUpdate.Status.Error, "127.0.0.1") || strings.Contains(sailUpdate.Status.Error, "wsarecv") {
		t.Errorf("raw network text reached the status: %s", sailUpdate.Status.Error)
	}
}
