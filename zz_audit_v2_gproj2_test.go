package main

import "testing"

func TestAuditGrabberProjectsRollbackReload(t *testing.T) {
	a := testApp(t)
	a.mu.Lock()
	p, _ := a.saveGrabberProject("Site", "https://example.com/a/", 1, "*.zip", "")
	dir := a.dir
	a.dir = dir + "/nope/x"
	_, e := a.saveGrabberProject("site", "https://example.com/b/", 2, "", "")
	t.Logf("failed update: %v stored=%+v", e, a.state.GrabberProjects)
	a.dir = dir
	a.mu.Unlock()
	b, e := newApp(dir)
	if e == nil {
		t.Logf("reloaded: %+v (id kept=%v)", b.state.GrabberProjects, len(b.state.GrabberProjects) == 1 && b.state.GrabberProjects[0].ID == p.ID)
	} else {
		t.Logf("reload err %v", e)
	}
}
