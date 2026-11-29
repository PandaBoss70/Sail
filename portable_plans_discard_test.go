package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// retainedFixture: an imported job restarted so the old entry is retained, with a
// part, a segment and a foreign neighbor in the same folder. Fixtures only.
func enableDiscard(t *testing.T) {
	portableDiscardEnabled = true
	t.Cleanup(func() { portableDiscardEnabled = false })
}

func TestPortableDiscardUnavailableByDefault(t *testing.T) {
	a, old, id, part, _ := retainedFixture(t)
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, e := a.reviewPortableDiscard(id); e != errDiscardUnavailable {
		t.Fatal("must be unavailable", e)
	}
	if _, e := a.applyPortableDiscard(id, "x"); e != errDiscardUnavailable || !old.PortableRetained {
		t.Fatal("apply must be unavailable", e)
	}
	if b, _ := os.ReadFile(part); string(b) != "keep" {
		t.Fatal("bytes changed")
	}
}

func retainedFixture(t *testing.T) (*App, *Job, string, string, string) {
	a, old, id := offlockFixture(t)
	a.mu.Lock()
	_, _, tok, e := a.reviewPortableRestart(id)
	if e == nil {
		_, e = a.applyPortableRestart(id, tok)
	}
	a.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	_, part := a.paths(old)
	seg := part + ".segment-0"
	os.WriteFile(seg, []byte("segment-bytes"), 0600)
	foreign := part + "-foreign-neighbor"
	os.WriteFile(foreign, []byte("foreign"), 0600)
	return a, old, id, part, seg + "|" + foreign
}

func TestPortableDiscardRemovesOnlyReviewedFilesAndClearsFlag(t *testing.T) {
	enableDiscard(t)
	a, old, id, part, rest := retainedFixture(t)
	seg, foreign, _ := strings.Cut(rest, "|")
	a.mu.Lock()
	defer a.mu.Unlock()
	v, e := a.reviewPortableDiscard(id)
	if e != nil || len(v.Paths) != 2 {
		t.Fatal(e, v)
	}
	removed, e := a.applyPortableDiscard(id, v.Token)
	if e != nil || len(removed) != 2 || old.PortableRetained {
		t.Fatal("discard", e)
	}
	for _, p := range []string{part, seg} {
		if _, e := os.Lstat(p); !os.IsNotExist(e) {
			t.Fatal("not removed", p)
		}
	}
	if b, _ := os.ReadFile(foreign); string(b) != "foreign" {
		t.Fatal("foreign neighbor touched")
	}
	if _, e = a.applyPortableDiscard(id, v.Token); e == nil {
		t.Fatal("replay must refuse")
	}
}

func TestPortableDiscardRefusesSwapNewSegmentSymlinkAndStale(t *testing.T) {
	for _, kind := range []string{"swap", "grown", "newsegment", "symlink", "member"} {
		t.Run(kind, func(t *testing.T) {
			enableDiscard(t)
			a, old, id, part, rest := retainedFixture(t)
			seg, _, _ := strings.Cut(rest, "|")
			a.mu.Lock()
			defer a.mu.Unlock()
			if kind == "symlink" {
				os.Remove(seg)
				target := t.TempDir() + "/foreign-target"
				os.WriteFile(target, []byte("keep"), 0600)
				os.Symlink(target, seg)
				if _, e := a.reviewPortableDiscard(id); e == nil {
					t.Fatal("symlink review must refuse")
				}
				if b, _ := os.ReadFile(target); string(b) != "keep" {
					t.Fatal("target touched")
				}
				return
			}
			v, e := a.reviewPortableDiscard(id)
			if e != nil {
				t.Fatal(e)
			}
			switch kind {
			case "swap": // same size, different file identity
				os.Remove(part)
				os.WriteFile(part, []byte("keep"), 0600)
			case "grown":
				os.WriteFile(seg, []byte("segment-bytes-more"), 0600)
			case "newsegment":
				os.WriteFile(part+".segment-1", []byte("late"), 0600)
			case "member":
				old.Error = "changed"
			}
			if _, e = a.applyPortableDiscard(id, v.Token); e == nil {
				t.Fatal("must refuse")
			}
			if !old.PortableRetained {
				t.Fatal("flag cleared despite refusal")
			}
			for _, p := range []string{seg, part} {
				if _, e := os.Lstat(p); e != nil && kind != "member" {
					t.Fatal("file removed despite refusal", p)
				}
			}
		})
	}
}

func TestPortableDiscardOffLockResponsiveAndSaveFailKeepsFlag(t *testing.T) {
	enableDiscard(t)
	a, old, id, _, _ := retainedFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	orig := portableDiscardInspector
	defer func() { portableDiscardInspector = orig }()
	portableDiscardInspector = func(p string) ([]portableRetainedPath, []os.FileInfo, error) {
		close(entered)
		<-release
		return orig(p)
	}
	done := make(chan error, 1)
	var v *portableDiscardView
	a.mu.Lock()
	go func() {
		var e error
		v, e = a.reviewPortableDiscard(id)
		a.mu.Unlock()
		done <- e
	}()
	<-entered
	ok := make(chan bool, 1)
	go func() { a.mu.Lock(); a.mu.Unlock(); ok <- true }()
	select {
	case <-ok:
	case <-time.After(2 * time.Second):
		t.Fatal("lock held during blocked discard inspection")
	}
	close(release)
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.dir = old.Folder + string(os.PathSeparator) + "blockfile"
	os.WriteFile(a.dir, []byte("x"), 0600)
	if _, e := a.applyPortableDiscard(id, v.Token); e == nil || !old.PortableRetained {
		t.Fatal("save failure must keep the flag", e)
	}
}

// The only way users reach discard is the HTTP route. It must refuse and
// change nothing, with the flag at its default.
func TestPortableDiscardRouteCannotDelete(t *testing.T) {
	if portableDiscardEnabled {
		t.Fatal("flag must default to false")
	}
	a, old, id, part, rest := retainedFixture(t)
	seg, _, _ := strings.Cut(rest, "|")
	a.host = "127.0.0.1:18445"
	a.token = "testtoken"
	call := func(q map[string]interface{}) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(q)
		r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/portable-plans", bytes.NewReader(raw))
		r.Header.Set("Origin", "http://"+a.host)
		r.Header.Set("X-Sail", "1")
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w
	}
	for _, q := range []map[string]interface{}{
		{"Action": "retained-discard-review", "ID": id},
		{"Action": "retained-discard", "ID": id, "Token": "anything"},
	} {
		w := call(q)
		if w.Code == 200 || !strings.Contains(w.Body.String(), "not available") {
			t.Fatal("route must refuse", q["Action"], w.Code, w.Body.String())
		}
	}
	for _, p := range []string{part, seg} {
		if _, e := os.Lstat(p); e != nil {
			t.Fatal("file removed", p)
		}
	}
	if !old.PortableRetained {
		t.Fatal("pointer cleared")
	}
}
