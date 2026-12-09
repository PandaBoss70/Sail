package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testApp(t *testing.T) *App {
	t.Helper()
	// What one test taught Sail about 127.0.0.1 must not shape the next test.
	learnedHosts.Lock()
	learnedHosts.m = map[string]learnedHost{}
	learnedHosts.Unlock()
	a, e := newApp(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	a.state.Folder = filepath.Join(t.TempDir(), "files")
	// A test app starts with no download rules and no tracker list, so a download goes where the test says. The
	// built-in rules and the default tracker list are seeded by newApp and are covered by their own test.
	a.state.SmartRules = nil
	a.state.SmartRulesSeeded = true
	a.state.TrackerListURL = ""
	a.host = "127.0.0.1:12345"
	a.token = "abc"
	return a
}
func TestFilenameAndURL(t *testing.T) {
	for _, s := range []string{"../CON.exe", "..\\file.exe", "a:b?.zip", "", "../../x"} {
		n := safeName(s)
		if strings.ContainsAny(n, "/\\:") || n == "" {
			t.Fatal(n)
		}
	}
	for _, s := range []string{"file:///etc/passwd", "ftp://server/a", "javascript:alert(1)", "https://u:p@example.com/a"} {
		if validateURL(s) == nil {
			t.Fatal(s)
		}
	}
	if e := validateURL("https://example.com/a.zip"); e != nil {
		t.Fatal(e)
	}
}
func TestDownload(t *testing.T) {
	data := bytes.Repeat([]byte("Sail-download-test-1234567890"), 10000)
	for _, resume := range []bool{false, true} {
		t.Run(fmt.Sprint(resume), func(t *testing.T) {
			var ranged bool
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", "\"test\"")
				if r.Header.Get("Range") != "" {
					ranged = true
				}
				http.ServeContent(w, r, "sample.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
			}))
			defer s.Close()
			a := testApp(t)
			j := &Job{ID: "test", URL: s.URL, Name: "sample.bin", Status: "downloading", Running: true}
			a.state.Jobs = []*Job{j}
			if resume {
				os.MkdirAll(a.state.Folder, 0700)
				_, p := a.paths(j)
				os.WriteFile(p, data[:50000], 0600)
				j.ETag = "\"test\""
			}
			a.download(context.Background(), j)
			if j.Status != "complete" {
				t.Fatal(j.Status, j.Error)
			}
			f, _ := a.paths(j)
			got, e := os.ReadFile(f)
			if e != nil || !bytes.Equal(got, data) {
				t.Fatal("mismatch", e)
			}
			if ranged != resume {
				t.Fatal("range mismatch")
			}
		})
	}
}
func TestNoRangeFallback(t *testing.T) {
	data := bytes.Repeat([]byte("new"), 1000)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Header().Set("ETag", "\"new\""); w.Write(data) }))
	defer s.Close()
	a := testApp(t)
	j := &Job{ID: "a", URL: s.URL, Name: "x.bin", Status: "downloading", ETag: "\"old\""}
	os.MkdirAll(a.state.Folder, 0700)
	f, p := a.paths(j)
	os.WriteFile(p, []byte("old content"), 0600)
	a.download(context.Background(), j)
	got, _ := os.ReadFile(f)
	if !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal(j.Status, j.Error)
	}
}
func TestNoOverwriteAndError(t *testing.T) {
	a := testApp(t)
	os.MkdirAll(a.state.Folder, 0700)
	j := &Job{ID: "a", URL: "http://127.0.0.1:1", Name: "x", Status: "downloading"}
	f, _ := a.paths(j)
	os.WriteFile(f, []byte("keep"), 0600)
	a.download(context.Background(), j)
	got, _ := os.ReadFile(f)
	if j.Status != "error" || string(got) != "keep" {
		t.Fatal("overwrote")
	}
	j.Name = "y"
	j.Status = "downloading"
	a.download(context.Background(), j)
	if j.Status != "error" {
		t.Fatal("connection error ignored")
	}
}
func TestRequestSecurity(t *testing.T) {
	a := testApp(t)
	cases := []struct {
		host, path, header string
		want               int
	}{{"evil.test", "/abc/state", "1", 403}, {a.host, "/wrong/state", "1", 404}, {a.host, "/abc/state", "", 403}, {a.host, "/abc/state", "1", 200}}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "http://"+c.host+c.path, nil)
		r.Header.Set("X-Sail", c.header)
		w := httptest.NewRecorder()
		a.handler(w, r)
		if w.Code != c.want {
			t.Fatal(c, w.Code)
		}
	}
	r := httptest.NewRequest("POST", "http://"+a.host+"/abc/add", strings.NewReader(`{"URL":"https://example.com/a"}`))
	r.Header.Set("X-Sail", "1")
	r.Header.Set("Origin", "https://evil.test")
	w := httptest.NewRecorder()
	a.handler(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}
func TestPersistence(t *testing.T) {
	a := testApp(t)
	a.state.Jobs = []*Job{{ID: "a", Name: "x", Status: "downloading", Done: 42}}
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	if b.state.Jobs[0].Status != "paused" || b.state.Jobs[0].Done != 42 {
		t.Fatal("bad restore")
	}
}
func TestPauseAndLimit(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", "\"slow\"")
		w.Header().Set("Content-Length", "1048576")
		for i := 0; i < 32; i++ {
			if _, e := w.Write(make([]byte, 32768)); e != nil {
				return
			}
			w.(http.Flusher).Flush()
			time.Sleep(10 * time.Millisecond)
		}
	}))
	defer s.Close()
	a := testApp(t)
	a.state.Limit = 65536
	j := &Job{ID: "slow", Name: "slow.bin", URL: s.URL, Status: "downloading", Running: true}
	a.state.Jobs = []*Job{j}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	go func() { a.download(ctx, j); done <- true }()
	time.Sleep(160 * time.Millisecond)
	a.mu.Lock()
	j.Status = "paused"
	a.mu.Unlock()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("pause stuck")
	}
	if j.Done >= 1048576 || j.Status != "paused" {
		t.Fatal("pause failed")
	}
	_, p := a.paths(j)
	st, e := os.Stat(p)
	if e != nil || st.Size() == 0 {
		t.Fatal("partial missing")
	}
}
