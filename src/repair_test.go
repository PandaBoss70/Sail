package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func repairRequest(t *testing.T, a *App, route string, body map[string]interface{}) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/"+route, bytes.NewReader(b))
	r.Header.Set("X-Sail", "1")
	w := httptest.NewRecorder()
	a.handler(w, r)
	return w
}
func prepareTest(t *testing.T, a *App, name string) *Job {
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://example.test/" + name, "Name": name, "RequestID": "test-" + name})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	return a.state.Jobs[len(a.state.Jobs)-1]
}
func TestRepairPreflightDestinationScheduleAndCancel(t *testing.T) {
	a := testApp(t)
	j := prepareTest(t, a, "a.zip")
	if j.Status != "pending" || j.Running {
		t.Fatal("started without review")
	}
	folder := filepath.Join(t.TempDir(), "new")
	at := time.Now().Add(time.Hour).Unix()
	w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "schedule", "Name": "different.zip", "Folder": folder, "ScheduledAt": at})
	if w.Code != 200 || j.Status != "scheduled" || j.ScheduledAt != at || j.Folder != folder {
		t.Fatal(w.Body.String(), j)
	}
	a.scheduleStep()
	if j.Running {
		t.Fatal("future job ran early")
	}
	b, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	if b.state.Jobs[0].ScheduledAt != at || b.state.Jobs[0].Status != "scheduled" {
		t.Fatal("schedule not durable")
	}
	j2 := prepareTest(t, a, "cancel.zip")
	w = repairRequest(t, a, "decision", map[string]interface{}{"ID": j2.ID, "Action": "cancel"})
	if w.Code != 200 || j2.Status != "canceled" {
		t.Fatal(w.Body.String())
	}
}
func TestRepairStartNowUnholdsAndNoOverwrite(t *testing.T) {
	a := testApp(t)
	a.state.QueuePaused = true
	j := prepareTest(t, a, "file.zip")
	f := t.TempDir()
	os.WriteFile(filepath.Join(f, "file.zip"), []byte("keep"), 0600)
	w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "start", "Name": "file.zip", "Folder": f})
	if w.Code == 200 || j.Status != "pending" {
		t.Fatal("overwrote")
	}
	w = repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "start", "Name": "new.zip", "Folder": f})
	if w.Code != 200 || a.state.QueuePaused || j.Status != "queued" {
		t.Fatal(w.Body.String())
	}
	data, _ := os.ReadFile(filepath.Join(f, "file.zip"))
	if string(data) != "keep" {
		t.Fatal("file changed")
	}
}
func TestRepairRemoveListOnlyAndActiveGuard(t *testing.T) {
	a := testApp(t)
	p := filepath.Join(a.state.Folder, "keep.bin")
	os.MkdirAll(a.state.Folder, 0700)
	os.WriteFile(p, []byte("keep"), 0600)
	a.state.Jobs = []*Job{{ID: "done", Name: "keep.bin", Status: "complete"}, {ID: "run", Status: "downloading", Running: true}}
	if a.removeEntries("", true) == nil || len(a.state.Jobs) != 2 {
		t.Fatal("cleared running")
	}
	if e := a.removeEntries("done", false); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(p); e != nil {
		t.Fatal("deleted file")
	}
	a.state.Jobs[0].Running = false
	a.state.Jobs[0].Status = "paused"
	if e := a.removeEntries("", true); e != nil || len(a.state.Jobs) != 0 {
		t.Fatal(e)
	}
}
func TestRepairDownloadUsesJobFolder(t *testing.T) {
	data := []byte("content exactly")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(data) }))
	defer srv.Close()
	a := testApp(t)
	folder := t.TempDir()
	j := &Job{ID: "custom", URL: srv.URL, Name: "custom.bin", Folder: folder, Status: "queued"}
	a.state.Jobs = []*Job{j}
	a.scheduleStep()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		a.mu.Lock()
		done := j.Status == "complete"
		err := j.Error
		a.mu.Unlock()
		if done {
			break
		}
		if err != "" {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	b, e := os.ReadFile(filepath.Join(folder, "custom.bin"))
	if e != nil || !bytes.Equal(b, data) {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(a.state.Folder, "custom.bin")); !os.IsNotExist(e) {
		t.Fatal("wrong destination")
	}
}
func TestRepairScheduledJobWaitsWhileQueueHeld(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("scheduled")) }))
	defer srv.Close()
	a := testApp(t)
	a.state.QueuePaused = true
	j := &Job{ID: "due", URL: srv.URL, Name: "due.bin", Status: "scheduled", ScheduledAt: time.Now().Unix() - 1}
	a.state.Jobs = []*Job{j}
	a.scheduleStep()
	a.mu.Lock()
	started := j.Running
	a.mu.Unlock()
	if started || j.Status != "scheduled" {
		t.Fatal("due schedule started while the queue was held")
	}
	// Once the queue runs again, the still-due job starts.
	a.mu.Lock()
	a.state.QueuePaused = false
	a.mu.Unlock()
	a.scheduleStep()
	a.mu.Lock()
	started = j.Running
	a.mu.Unlock()
	if !started {
		t.Fatal("due schedule did not start after the queue resumed")
	}
	for n := 0; n < 100; n++ {
		a.mu.Lock()
		done := !j.Running
		a.mu.Unlock()
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("did not finish")
}
