package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func grabberCall(a *App, q map[string]interface{}) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(q)
	r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/grabber", bytes.NewReader(raw))
	r.Header.Set("Origin", "http://"+a.host)
	r.Header.Set("X-Sail", "1")
	w := httptest.NewRecorder()
	a.handler(w, r)
	return w
}

func TestGrabberProjectsSaveListDeleteAndPersist(t *testing.T) {
	a := testApp(t)
	a.host = "127.0.0.1:18446"
	a.token = "testtoken"
	w := grabberCall(a, map[string]interface{}{"Action": "project-save", "Name": " Docs ", "URL": "https://example.com/docs/", "Depth": 2, "Include": "*.pdf", "Exclude": "*draft*"})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var saved struct{ Project GrabberProject }
	json.Unmarshal(w.Body.Bytes(), &saved)
	if saved.Project.Name != "Docs" || saved.Project.Depth != 2 || saved.Project.ID == "" {
		t.Fatal(saved)
	}
	// Same name (case-insensitive) updates in place, keeping the ID.
	w = grabberCall(a, map[string]interface{}{"Action": "project-save", "Name": "docs", "URL": "https://example.com/docs/", "Depth": 1})
	var again struct{ Project GrabberProject }
	json.Unmarshal(w.Body.Bytes(), &again)
	if len(a.state.GrabberProjects) != 1 || again.Project.ID != saved.Project.ID || again.Project.Depth != 1 {
		t.Fatal("update in place", a.state.GrabberProjects)
	}
	// Persisted state holds only form values: no findings, cookies or secrets.
	b, _ := os.ReadFile(filepath.Join(a.dir, "state.json"))
	if !strings.Contains(string(b), "GrabberProjects") {
		t.Fatal("not persisted")
	}
	w = grabberCall(a, map[string]interface{}{"Action": "project-list"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "example.com/docs/") {
		t.Fatal(w.Body.String())
	}
	if a.grabber.running || a.grabber.handle != "" || a.grabber.review != "" {
		t.Fatal("saving must not start or prepare a scan")
	}
	w = grabberCall(a, map[string]interface{}{"Action": "project-delete", "ID": saved.Project.ID})
	if w.Code != 200 || len(a.state.GrabberProjects) != 0 {
		t.Fatal("delete", w.Code)
	}
	if w = grabberCall(a, map[string]interface{}{"Action": "project-delete", "ID": "nope"}); w.Code != 400 {
		t.Fatal("unknown delete must refuse")
	}
}

func TestGrabberProjectsRefuseInvalidAndRollBackOnSaveFailure(t *testing.T) {
	a := testApp(t)
	bad := []map[string]interface{}{
		{"Name": "", "URL": "https://example.com/"},
		{"Name": "x\x00y", "URL": "https://example.com/"},
		{"Name": strings.Repeat("n", 81), "URL": "https://example.com/"},
		{"Name": "p", "URL": "https://example.com:8443/"},
		{"Name": "p", "URL": "https://user:pw@example.com/"},
		{"Name": "p", "URL": "https://example.com/", "Depth": 9},
		{"Name": "p", "URL": "https://example.com/", "Include": strings.Repeat("a,", 40)},
	}
	for i, q := range bad {
		d, _ := q["Depth"].(int)
		inc, _ := q["Include"].(string)
		if _, e := a.saveGrabberProject(q["Name"].(string), q["URL"].(string), d, inc, ""); e == nil {
			t.Fatal("must refuse", i)
		}
	}
	if len(a.state.GrabberProjects) != 0 {
		t.Fatal("invalid saved")
	}
	a.dir = filepath.Join(t.TempDir(), "blockfile")
	os.WriteFile(a.dir, []byte("x"), 0600)
	if _, e := a.saveGrabberProject("ok", "https://example.com/", 0, "", ""); e == nil || len(a.state.GrabberProjects) != 0 {
		t.Fatal("save failure must roll back", e)
	}
}

func TestGrabberProjectsLimit(t *testing.T) {
	a := testApp(t)
	for i := 0; i < maxGrabberProjects; i++ {
		if _, e := a.saveGrabberProject(strings.Repeat("a", 1)+string(rune('A'+i%26))+strings.Repeat("b", i/26), "https://example.com/", 0, "", ""); e != nil {
			t.Fatal(i, e)
		}
	}
	if _, e := a.saveGrabberProject("overflow", "https://example.com/", 0, "", ""); e == nil {
		t.Fatal("limit")
	}
}

func scanFor(t *testing.T, a *App, start string, depth int, status string, urls ...string) string {
	scope, e := newGrabberScope(start, depth, 50, 200)
	if e != nil {
		t.Fatal(e)
	}
	token, e := a.grabber.prepare(scope, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	a.grabber.mu.Lock()
	links := make([]sailGrabberLink, len(urls))
	for i, u := range urls {
		links[i] = sailGrabberLink{u, "file"}
	}
	a.grabber.result = sailGrabberResult{Links: links, Pages: 3, Status: status}
	a.grabber.mu.Unlock()
	return token
}

func TestGrabberSnapshotCompareSemantics(t *testing.T) {
	a := testApp(t)
	p, e := a.saveGrabberProject("Docs", "https://example.com/docs/", 1, "", "")
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	t1 := scanFor(t, a, "https://example.com/docs/", 1, "finished-limited-scan", "https://example.com/docs/a.pdf", "https://example.com/docs/b.pdf?x=secret", "https://example.com/docs/a.pdf")
	info, e := a.saveGrabberSnapshot(p.ID, t1, now)
	if e != nil || info.Count != 2 || !info.Complete {
		t.Fatal("snapshot", e, info)
	}
	// The list route never returns stored URLs, only a summary.
	b, _ := json.Marshal(a.state.GrabberProjects[0].view())
	if strings.Contains(string(b), "secret") || strings.Contains(string(b), "a.pdf") {
		t.Fatal("list view leaks stored URLs", string(b))
	}
	// Complete scan: new and not-seen are both reported, worded as not-seen.
	t2 := scanFor(t, a, "https://example.com/docs/", 1, "finished-limited-scan", "https://example.com/docs/a.pdf", "https://example.com/docs/c.pdf")
	c, e := a.compareGrabberSnapshot(p.ID, t2, now)
	if e != nil || len(c.New) != 1 || c.New[0] != "https://example.com/docs/c.pdf" || !c.NotSeenShown || len(c.NotSeen) != 1 || !c.NewIsReliable {
		t.Fatal("complete compare", e, c)
	}
	// Incomplete current scan: nothing may be inferred as gone.
	t3 := scanFor(t, a, "https://example.com/docs/", 1, "page-failed-partial", "https://example.com/docs/a.pdf")
	c, e = a.compareGrabberSnapshot(p.ID, t3, now)
	if e != nil || c.NotSeenShown || len(c.NotSeen) != 0 || c.CurrentComplete {
		t.Fatal("incomplete compare must not infer removal", e, c)
	}
	// Compare is read-only.
	if len(a.state.GrabberProjects[0].Snapshot.URLs) != 2 {
		t.Fatal("compare mutated the snapshot")
	}
}

func TestGrabberSnapshotBindingAndLifecycle(t *testing.T) {
	a := testApp(t)
	p, _ := a.saveGrabberProject("Docs", "https://example.com/docs/", 1, "", "")
	now := time.Now()
	// Scan of a different scope or depth is refused.
	for _, tk := range []string{
		scanFor(t, a, "https://example.com/other/", 1, "finished-limited-scan", "https://example.com/other/a"),
		scanFor(t, a, "https://example.com/docs/", 2, "finished-limited-scan", "https://example.com/docs/a"),
	} {
		if _, e := a.saveGrabberSnapshot(p.ID, tk, now); e == nil {
			t.Fatal("mismatched scope must refuse")
		}
	}
	if _, e := a.saveGrabberSnapshot(p.ID, "bogus", now); e == nil {
		t.Fatal("bad token must refuse")
	}
	if _, e := a.saveGrabberSnapshot(p.ID, scanFor(t, a, "https://example.com/docs/", 1, "finished-limited-scan"), now); e == nil {
		t.Fatal("empty scan must not save")
	}
	// A partial scan is stored as incomplete.
	info, e := a.saveGrabberSnapshot(p.ID, scanFor(t, a, "https://example.com/docs/", 1, "page-limit-partial", "https://example.com/docs/a"), now)
	if e != nil || info.Complete {
		t.Fatal("partial must be flagged incomplete", e, info)
	}
	// Re-saving the project with the same scope keeps the snapshot; a changed scope drops it.
	a.saveGrabberProject("docs", "https://example.com/docs/", 1, "*.pdf", "")
	if a.state.GrabberProjects[0].Snapshot == nil {
		t.Fatal("same scope must keep snapshot")
	}
	a.saveGrabberProject("docs", "https://example.com/docs/", 2, "", "")
	if a.state.GrabberProjects[0].Snapshot != nil {
		t.Fatal("changed scope must drop snapshot")
	}
	// Clear and delete remove stored URLs; save failure rolls back.
	a.saveGrabberSnapshot(p.ID, scanFor(t, a, "https://example.com/docs/", 2, "finished-limited-scan", "https://example.com/docs/z"), now)
	a.dir = filepath.Join(t.TempDir(), "blockfile")
	os.WriteFile(a.dir, []byte("x"), 0600)
	if e := a.clearGrabberSnapshot(p.ID); e == nil || a.state.GrabberProjects[0].Snapshot == nil {
		t.Fatal("clear save failure must roll back", e)
	}
	a.dir = t.TempDir()
	if e := a.clearGrabberSnapshot(p.ID); e != nil || a.state.GrabberProjects[0].Snapshot != nil {
		t.Fatal("clear", e)
	}
}

func TestGrabberSnapshotNeverRunsScan(t *testing.T) {
	a := testApp(t)
	p, _ := a.saveGrabberProject("Docs", "https://example.com/docs/", 0, "", "")
	if _, e := a.compareGrabberSnapshot(p.ID, "tok", time.Now()); e == nil {
		t.Fatal("no snapshot")
	}
	if a.grabber.running {
		t.Fatal("must not start a scan")
	}
}

func TestGrabberProjectNameRejectsFormatCharacters(t *testing.T) {
	a := testApp(t)
	for _, n := range []string{"a\u202eb", "a\u200bb", "a\u2066b", "a\ufeffb"} {
		if _, e := a.saveGrabberProject(n, "https://example.com/", 0, "", ""); e == nil {
			t.Fatalf("name %q must be refused", n)
		}
	}
}
