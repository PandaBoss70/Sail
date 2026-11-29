package main

import (
	"os"
	"strings"
	"testing"
)

func TestAuditGrabberProjects(t *testing.T) {
	a := testApp(t)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, u := range []string{"https://user:pw@example.com/a/", "https://example.com/a/?token=SECRET#frag", "https://example.com:8443/a/", "http://example.com/a/", "ftp://example.com/", "https://example.com/a/\x00", "https://EXAMPLE.com/A/../b/", "https://127.0.0.1/a/", "https://localhost/a/", "https://xn--e1afmkfd.xn--p1ai/пример"} {
		p, e := a.saveGrabberProject("n-"+u[:8], u, 1, "", "")
		t.Logf("URL %-45q -> saved=%q err=%v", u, p.URL, e)
	}
	for _, n := range []string{"a\u202eb", "a\u200bb", "a\u0000b", "  pad  ", strings.Repeat("я", 80), strings.Repeat("я", 81), "\u212a", "k", "ß", "SS", "e\u0301", "\u00e9"} {
		p, e := a.saveGrabberProject(n, "https://example.com/x/", 1, "", "")
		t.Logf("name %-14q -> stored=%q id=%s err=%v n=%d", n, p.Name, p.ID, e, len(a.state.GrabberProjects))
	}
	_, e := a.saveGrabberProject("bad filter", "https://example.com/x/", 1, "[", "")
	t.Logf("bad include: %v", e)
	_, e = a.saveGrabberProject("big", "https://example.com/x/", 1, strings.Repeat("a*", 4000), "")
	t.Logf("8000-char include: %v", e)
	_, e = a.saveGrabberProject("depth9", "https://example.com/x/", 9, "", "")
	t.Logf("depth 9: %v", e)
	_, e = a.saveGrabberProject("depthneg", "https://example.com/x/", -1, "", "")
	t.Logf("depth -1: %v", e)
	// cap
	for i := 0; i < 60; i++ {
		a.saveGrabberProject("cap"+string(rune('A'+i%26))+string(rune('a'+i/26)), "https://example.com/x/", 0, "", "")
	}
	t.Logf("count after fill=%d", len(a.state.GrabberProjects))
	_, e = a.saveGrabberProject("overflow-new", "https://example.com/x/", 0, "", "")
	t.Logf("new at cap: %v", e)
	_, e = a.saveGrabberProject("CAPAA", "https://example.com/y/", 2, "", "")
	t.Logf("update at cap (case-insens): %v n=%d", e, len(a.state.GrabberProjects))
	// persisted file content
	b, _ := readFileForAudit(a)
	t.Logf("persisted contains SECRET=%v user:pw=%v", strings.Contains(b, "SECRET"), strings.Contains(b, "pw@"))
	// rollback
	a.dir = a.dir + "/nope/x"
	n := len(a.state.GrabberProjects)
	_, e = a.saveGrabberProject("rollback", "https://example.com/z/", 0, "", "")
	t.Logf("save fail: %v count %d->%d", e, n, len(a.state.GrabberProjects))
	e = a.deleteGrabberProject(a.state.GrabberProjects[0].ID)
	t.Logf("delete fail: %v count=%d", e, len(a.state.GrabberProjects))
}

func readFileForAudit(a *App) (string, error) {
	b, e := osReadDirFiles(a.dir)
	return b, e
}

func osReadDirFiles(dir string) (string, error) {
	var sb strings.Builder
	es, e := os.ReadDir(dir)
	for _, x := range es {
		if !x.IsDir() {
			b, _ := os.ReadFile(dir + "/" + x.Name())
			sb.Write(b)
		}
	}
	return sb.String(), e
}
