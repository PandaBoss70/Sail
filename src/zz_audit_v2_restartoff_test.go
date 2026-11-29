package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func auditRestartRev(t *testing.T) (*App, *Job, string) {
	a, old, _ := offlockFixture(t)
	a.mu.Lock()
	_, _, tok, e := a.reviewPortableRestart(old.ID)
	a.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	return a, old, tok
}

func TestAuditRestartOffLockNamespaceAfterInspection(t *testing.T) {
	for _, kind := range []string{"final", "part", "segment"} {
		a, old, tok := auditRestartRev(t)
		orig := portablePlanFSInspector
		portablePlanFSInspector = func(in portablePlanFSInput) error {
			e := orig(in)
			if kind == "final" {
				os.WriteFile(filepath.Join(old.Folder, old.Name), []byte("foreign"), 0600)
			}
			return e
		}
		oldPart := func() string { _, p := a.paths(old); return p }()
		oldBytes, _ := os.ReadFile(oldPart)
		a.mu.Lock()
		ids, e := a.applyPortableRestartOffLock(old.ID, tok)
		a.mu.Unlock()
		portablePlanFSInspector = orig
		t.Logf("%s: apply err=%v ids=%d permit=%v oldStatus=%s retained=%v jobs=%d", kind, e, len(ids), a.portableAdmitPermit == nil, old.Status, old.PortableRetained, len(a.state.Jobs))
		if e != nil {
			b, _ := os.ReadFile(filepath.Join(old.Folder, old.Name))
			t.Logf("  refused: final=%q oldPartKept=%v", b, func() bool { x, _ := os.ReadFile(oldPart); return string(x) == string(oldBytes) }())
			continue
		}
		var nj *Job
		for _, j := range a.state.Jobs {
			if j.ID == ids[0] {
				nj = j
			}
		}
		_, np := a.paths(nj)
		var planted string
		switch kind {
		case "part":
			planted = np
		case "segment":
			planted = np + ".segment-0"
		}
		if planted != "" {
			os.WriteFile(planted, []byte("foreign-x"), 0600)
		}
		a.download(context.Background(), nj)
		b, _ := os.ReadFile(planted)
		t.Logf("  start: status=%s err=%q planted=%q oldPartKept=%v", nj.Status, nj.Error, b, func() bool { x, _ := os.ReadFile(oldPart); return string(x) == string(oldBytes) }())
	}
}

func TestAuditRestartOffLockCAS(t *testing.T) {
	// stale/replayed token, member drift, foreign final before apply, save failure rollback
	a, old, tok := auditRestartRev(t)
	a.mu.Lock()
	_, e := a.applyPortableRestartOffLock(old.ID, "wrong")
	t.Logf("wrong token: %v", e)
	_, e = a.applyPortableRestartOffLock(old.ID, tok)
	t.Logf("slot cleared by wrong token? exact token after: %v", e)
	a.mu.Unlock()

	a, old, tok = auditRestartRev(t)
	os.WriteFile(filepath.Join(old.Folder, old.Name), []byte("foreign"), 0600)
	a.mu.Lock()
	_, e = a.applyPortableRestartOffLock(old.ID, tok)
	t.Logf("foreign final before apply: %v old=%s retained=%v jobs=%d permit=%v", e, old.Status, old.PortableRetained, len(a.state.Jobs), a.portableAdmitPermit == nil)
	a.mu.Unlock()

	a, old, tok = auditRestartRev(t)
	a.dir = filepath.Join(old.Folder, "blockfile")
	os.WriteFile(a.dir, []byte("x"), 0600)
	a.mu.Lock()
	_, e = a.applyPortableRestartOffLock(old.ID, tok)
	t.Logf("save failure: %v old=%s retained=%v jobs=%d receipts=%d permit=%v", e, old.Status, old.PortableRetained, len(a.state.Jobs), len(a.state.BatchReceipts), a.portableAdmitPermit == nil)
	a.mu.Unlock()

	a, old, tok = auditRestartRev(t)
	a.mu.Lock()
	ids, e := a.applyPortableRestartOffLock(old.ID, tok)
	t.Logf("success: %v ids=%d old=%s retained=%v", e, len(ids), old.Status, old.PortableRetained)
	_, e = a.applyPortableRestartOffLock(old.ID, tok)
	t.Logf("replay: %v jobs=%d", e, len(a.state.Jobs))
	a.mu.Unlock()
}
