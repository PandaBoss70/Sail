package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDesktopVideoHandoff(t *testing.T) {
	a := testApp(t)
	a.desktop = true
	post := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/abc/desktop-video", strings.NewReader(body))
		r.Host = a.host
		r.Header.Set("X-Sail", "1")
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w
	}
	if post(`{"URL":"https://example.test/video.mp4","Title":"عنوان الفيديو"}`).Code != 200 {
		t.Fatal("handoff failed")
	}
	if a.pendingVideoTitle != "عنوان الفيديو" {
		t.Fatal("title lost")
	}
	if post(`{"URL":"https://example.test/other.mp4"}`).Code != 400 {
		t.Fatal("pending overwritten")
	}
	r := httptest.NewRequest("GET", "/abc/state", nil)
	r.Host = a.host
	r.Header.Set("X-Sail", "1")
	w := httptest.NewRecorder()
	a.handler(w, r)
	var state map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &state)
	if state["desktop"] != true || state["pendingVideoURL"] != "https://example.test/video.mp4" {
		t.Fatal("state missing handoff")
	}
	post(`{"Action":"clear","URL":"https://example.test/video.mp4"}`)
	if a.pendingVideoURL != "" {
		t.Fatal("not cleared")
	}
	if post(`{"URL":"file:///private"}`).Code != 400 {
		t.Fatal("nonhttp accepted")
	}
}

func TestDesktopClosePreservesFiles(t *testing.T) {
	a := testApp(t)
	a.state.Jobs = []*Job{{ID: "q", Status: "queued"}, {ID: "old", Status: "complete"}}
	a.prepareDesktopClose()
	if !a.state.QueuePaused || a.state.Jobs[1].Status != "complete" {
		t.Fatal("close damaged state")
	}
	b, e := newApp(a.dir)
	if e != nil || !b.state.QueuePaused {
		t.Fatal("close not saved")
	}
}

func TestDesktopExitCannotStartNamedOrDueWork(t *testing.T) {
	a := testApp(t)
	a.state.Queues = append(a.state.Queues, &DownloadQueue{ID: "extra", Name: "Extra", Running: true, Concurrent: 1})
	a.state.Jobs = []*Job{{ID: "due", QueueID: "extra", Status: "scheduled", ScheduledAt: 1, URL: "http://127.0.0.1:1/unexpected", Name: "must-not-start"}}
	a.prepareDesktopClose()
	a.scheduleStep()
	if a.state.Jobs[0].Running || a.state.Jobs[0].Status != "scheduled" {
		t.Fatal("exit launched scheduled job")
	}
	for _, q := range a.state.Queues {
		if q.Running {
			t.Fatal("exit left queue running")
		}
	}
}
