package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func doneRun(a *App, n *int32, mid func()) bool {
	now := time.Now()
	a.mu.Lock()
	a.state.Jobs = append([]*Job{{ID: "w", Status: "downloading", Running: true}}, a.state.Jobs...)
	a.doneStep(now)
	a.state.Jobs[0].Status, a.state.Jobs[0].Running = "complete", false
	a.doneStep(now.Add(time.Second))
	if mid != nil {
		mid()
	}
	a.doneStep(now.Add(time.Second + doneCountdown + time.Millisecond))
	a.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	return atomic.LoadInt32(n) == 1
}

func TestAuditDoneWhatCountsAsWork(t *testing.T) {
	for _, c := range []struct {
		name string
		job  *Job
	}{
		{"pending-review", &Job{ID: "p", URL: "https://x.example.org/a", Status: "pending", Decision: "awaiting"}},
		{"paused-vt-choice", &Job{ID: "v", URL: "https://x.example.org/a", Status: "paused", VTState: "choice-needed"}},
		{"paused-vt-unknown", &Job{ID: "u", URL: "https://x.example.org/a", Status: "paused", VTState: "unknown"}},
		{"paused-user", &Job{ID: "pu", Status: "paused"}},
		{"error-no-retry", &Job{ID: "e", Status: "error"}},
		{"complete-sync-candidate", &Job{ID: "s", Status: "complete", SyncCheckStatus: "candidate"}},
	} {
		a, n := doneApp(t)
		a.state.Jobs = []*Job{c.job}
		exited := doneRun(a, n, nil)
		t.Logf("%-26s -> auto-exit fires=%v", c.name, exited)
	}
}

func TestAuditDoneAdmissionRaceAfterFinalCheck(t *testing.T) {
	a, n := doneApp(t)
	// exitFn runs after doneStep released a.mu: admit a job in that window
	started := make(chan struct{})
	gate := make(chan struct{})
	var activeAtExit atomic.Bool
	a.exitFn = func() {
		close(started)
		<-gate
		a.mu.Lock()
		activeAtExit.Store(a.hasActiveWork())
		a.mu.Unlock()
		atomic.AddInt32(n, 1)
	}
	doneRun(a, n, nil)
	<-started
	a.mu.Lock()
	a.state.Jobs = append(a.state.Jobs, &Job{ID: "late", URL: "https://x.example.org/late.zip", Status: "queued", QueueID: "main", Folder: a.state.Folder})
	a.mu.Unlock()
	close(gate)
	time.Sleep(30 * time.Millisecond)
	t.Logf("exit callback still ran=%v with active work at exit=%v (no recheck/cancel in the exit closure)", atomic.LoadInt32(n) == 1, activeAtExit.Load())
	// real closure body: prepareDesktopClose does not look at hasActiveWork
	b := testApp(t)
	b.state.Jobs = []*Job{{ID: "late", URL: "https://x.example.org/late.zip", Status: "queued", QueueID: "main", Folder: b.state.Folder}}
	b.prepareDesktopClose()
	st, _ := os.ReadFile(filepath.Join(b.dir, "state.json"))
	c, _ := newApp(b.dir)
	t.Logf("after orderly close: late job status=%q closing=%v persisted=%v; restart loads status=%q QueuePaused=%v", b.state.Jobs[0].Status, b.closing, bytes.Contains(st, []byte(`"late"`)), c.state.Jobs[0].Status, c.state.QueuePaused)
	// admission after closing=true: add route still accepts?
	b.token = "abc"
	body, _ := json.Marshal(map[string]interface{}{"URL": "https://x.example.org/after-close.zip"})
	for _, route := range []string{"add", "preflight"} {
		r := httptest.NewRequest("POST", "http://"+b.host+"/abc/"+route, bytes.NewReader(body))
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", "http://"+b.host)
		w := httptest.NewRecorder()
		b.handler(w, r)
		t.Logf("route %s after closing=true -> %d jobs=%d", route, w.Code, len(b.state.Jobs))
	}
}

func TestAuditDoneSaveFailureAndRestart(t *testing.T) {
	a, n := doneApp(t)
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	if doneRun(a, n, nil) {
		t.Fatal("exited despite save failure")
	}
	if a.doneSawWork || !a.doneDeadline.IsZero() {
		t.Fatal("disarm state")
	}
	os.Remove(filepath.Join(a.dir, "state.tmp"))
	// after a failed save it stays disarmed until new work is seen (does not retry on its own)
	a.mu.Lock()
	a.doneStep(time.Now().Add(time.Hour))
	a.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	t.Logf("exit after save recovered without new work: %v (expected false: stays open)", atomic.LoadInt32(n) == 1)
	// saveWhenDone rollback
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	a.mu.Lock()
	e := a.saveWhenDone("")
	got := a.state.WhenDone
	a.mu.Unlock()
	if e == nil || got != "exit" {
		t.Fatal("rollback", e, got)
	}
	os.Remove(filepath.Join(a.dir, "state.tmp"))
	// restart: persisted exit setting does not arm until work is seen
	a.mu.Lock()
	a.save()
	a.mu.Unlock()
	b, _ := newApp(a.dir)
	var cnt int32
	b.exitFn = func() { atomic.AddInt32(&cnt, 1) }
	b.mu.Lock()
	b.doneStep(time.Now())
	b.doneStep(time.Now().Add(time.Hour))
	b.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	if b.state.WhenDone != "exit" || cnt != 0 {
		t.Fatal("restart", b.state.WhenDone, cnt)
	}
	if e := b.saveWhenDone("bogus"); e == nil {
		t.Fatal("invalid accepted")
	}
}

func TestAuditDoneRoutes(t *testing.T) {
	a := testApp(t)
	a.exitFn = func() {} // mock-only enable; production has the feature parked
	call := func(route, origin string, tok bool, body map[string]interface{}) int {
		if tok {
			body["ExpectedSettingsToken"] = a.settingsTokens()[route]
		}
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "http://"+a.host+"/abc/"+route, bytes.NewReader(b))
		r.Header.Set("X-Sail", "1")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w.Code
	}
	if c := call("when-done", "http://"+a.host, false, map[string]interface{}{"WhenDone": "exit"}); c != 409 {
		t.Fatal("no token", c)
	}
	if c := call("when-done", "chrome-extension://x", true, map[string]interface{}{"WhenDone": "exit"}); c != 403 {
		t.Fatal("ext", c)
	}
	if c := call("when-done-cancel", "chrome-extension://x", false, map[string]interface{}{}); c != 403 {
		t.Fatal("ext cancel", c)
	}
	if c := call("when-done", "https://evil.example", true, map[string]interface{}{"WhenDone": "exit"}); c != 403 {
		t.Fatal("foreign", c)
	}
	old := a.settingsTokens()["when-done"]
	if c := call("when-done", "http://"+a.host, true, map[string]interface{}{"WhenDone": "exit"}); c != 200 {
		t.Fatal("set", c)
	}
	if a.settingsTokens()["when-done"] == old {
		t.Fatal("token not rotated")
	}
	if c := call("when-done", "http://"+a.host, true, map[string]interface{}{"WhenDone": "shutdown"}); c == 200 {
		t.Fatal("shutdown accepted")
	}
}
