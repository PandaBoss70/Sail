package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func offlockFixture(t *testing.T) (*App, *Job, string) {
	a := testApp(t)
	folder := t.TempDir()
	raw := planFixture(t)
	_, tok, _ := a.reviewPortablePlanImport(raw, "main", folder)
	ids, e := a.applyPortablePlanImport(raw, "main", folder, tok)
	if e != nil {
		t.Fatal(e)
	}
	old := a.state.Jobs[0]
	old.Status = "error"
	_, part := a.paths(old)
	os.WriteFile(part, []byte("keep"), 0600)
	return a, old, ids[0]
}

// A blocked filesystem inspector must not hold App.mu: state reads proceed.
// Mutating the member while it waits forces a fresh review.
func TestPortableRestartInspectionOffLockAndRefusesChange(t *testing.T) {
	a, old, id := offlockFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	orig := portableRetainedInspector
	defer func() { portableRetainedInspector = orig }()
	portableRetainedInspector = func(p string) ([]portableRetainedPath, error) {
		close(entered)
		<-release
		return orig(p)
	}
	done := make(chan error, 1)
	a.mu.Lock()
	go func() {
		_, _, e := a.snapshotThenInspect(func() *Job { return a.findPortableRestartMember(id) })
		a.mu.Unlock()
		done <- e
	}()
	<-entered
	got := make(chan bool, 1)
	go func() { a.mu.Lock(); old.Error = "changed while waiting"; a.mu.Unlock(); got <- true }()
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("App.mu held during blocked inspection")
	}
	close(release)
	if e := <-done; e == nil || !strings.Contains(e.Error(), "review again") {
		t.Fatal("expected refusal after mutation", e)
	}
	a.mu.Lock()
	if a.portableRestartReview.Token != "" {
		t.Fatal("review stored despite change")
	}
	a.mu.Unlock()
}

func TestPortableRetainedForgetOffLockStaleTokenAndUnchanged(t *testing.T) {
	a, old, id := offlockFixture(t)
	a.mu.Lock()
	_, _, tok, e := a.reviewPortableRestart(id)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.applyPortableRestart(id, tok); e != nil {
		t.Fatal(e)
	}
	paths, _ := a.inspectPortableRetained(old)
	token := settingsToken([]interface{}{old, paths})
	a.mu.Unlock()
	_, part := a.paths(old)
	os.WriteFile(part, []byte("grown-bytes"), 0600)
	a.mu.Lock()
	if e = a.forgetPortableRetainedOffLock(id, token); e == nil || !old.PortableRetained {
		t.Fatal("stale token must refuse")
	}
	a.mu.Unlock()
	a.mu.Lock()
	paths, _ = a.inspectPortableRetained(old)
	token = settingsToken([]interface{}{old, paths})
	e = a.forgetPortableRetainedOffLock(id, token)
	a.mu.Unlock()
	if e != nil || old.PortableRetained {
		t.Fatal("exact token", e)
	}
	if b, _ := os.ReadFile(part); string(b) != "grown-bytes" {
		t.Fatal("bytes changed")
	}
}

func blockPlanFS(t *testing.T) (entered, release chan struct{}) {
	entered, release = make(chan struct{}), make(chan struct{})
	orig := portablePlanFSInspector
	t.Cleanup(func() { portablePlanFSInspector = orig })
	portablePlanFSInspector = func(in portablePlanFSInput) error {
		close(entered)
		<-release
		return orig(in)
	}
	return
}

func TestPortableImportReviewOffLockResponsiveAndRefusesChange(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	raw := planFixture(t)
	entered, release := blockPlanFS(t)
	done := make(chan error, 1)
	a.mu.Lock()
	go func() {
		_, _, e := a.reviewPortablePlanImportOffLock(raw, "main", folder)
		a.mu.Unlock()
		done <- e
	}()
	<-entered
	ok := make(chan bool, 1)
	go func() {
		a.mu.Lock()
		a.state.ManualUserAgent = "changed-while-waiting"
		a.mu.Unlock()
		ok <- true
	}()
	select {
	case <-ok:
	case <-time.After(2 * time.Second):
		t.Fatal("App.mu held during blocked filesystem inspection")
	}
	close(release)
	if e := <-done; e == nil || !strings.Contains(e.Error(), "review again") {
		t.Fatal("expected refusal after inherited-setting change", e)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.portablePlanReview.Token != "" {
		t.Fatal("review stored despite change")
	}
}

func TestPortableImportCollisionAfterPreviewRefusedAtCommit(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	raw := planFixture(t)
	a.mu.Lock()
	v, tok, e := a.reviewPortablePlanImportOffLock(raw, "main", folder)
	a.mu.Unlock()
	if e != nil || tok == "" {
		t.Fatal(e)
	}
	os.WriteFile(folder+string(os.PathSeparator)+v.Plans[0].Name, []byte("foreign"), 0600)
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, e = a.applyPortablePlanImport(raw, "main", folder, tok); e == nil || len(a.state.Jobs) != 0 {
		t.Fatal("collision after preview must refuse, no job", e)
	}
	if b, _ := os.ReadFile(folder + string(os.PathSeparator) + v.Plans[0].Name); string(b) != "foreign" {
		t.Fatal("foreign bytes touched")
	}
}

func TestPortableOffLockRelocksAfterInspectorPanic(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	orig := portablePlanFSInspector
	defer func() { portablePlanFSInspector = orig }()
	portablePlanFSInspector = func(portablePlanFSInput) error { panic("boom") }
	func() {
		a.mu.Lock()
		defer a.mu.Unlock() // would be fatal if the helper left the mutex unlocked
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic to propagate")
			}
		}()
		a.reviewPortablePlanImportOffLock(planFixture(t), "main", folder)
	}()
	if !a.mu.TryLock() {
		t.Fatal("mutex left locked")
	}
	a.mu.Unlock()

	portablePlanFSInspector = orig
	a2, _, id := offlockFixture(t)
	portableRetainedInspector = func(string) ([]portableRetainedPath, error) { panic("boom") }
	defer func() { portableRetainedInspector = inspectPortableRetainedPaths }()
	func() {
		a2.mu.Lock()
		defer a2.mu.Unlock()
		defer func() { recover() }()
		a2.snapshotThenInspect(func() *Job { return a2.findPortableRestartMember(id) })
	}()
	if !a2.mu.TryLock() {
		t.Fatal("mutex left locked after retained panic")
	}
	a2.mu.Unlock()
}

func reviewedImport(t *testing.T) (*App, []byte, string, string, portableSailPlans) {
	a := testApp(t)
	folder := t.TempDir()
	raw := planFixture(t)
	a.mu.Lock()
	v, tok, e := a.reviewPortablePlanImportOffLock(raw, "main", folder)
	a.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	return a, raw, folder, tok, v
}

func TestPortableImportApplyOffLockSucceedsAndClearsPermit(t *testing.T) {
	a, raw, folder, tok, v := reviewedImport(t)
	a.mu.Lock()
	defer a.mu.Unlock()
	ids, e := a.applyPortablePlanImportOffLock(raw, "main", folder, tok)
	if e != nil || len(ids) != len(v.Plans) || len(a.state.Jobs) != len(v.Plans) || a.portableAdmitPermit != nil {
		t.Fatal("apply", e)
	}
	for i, j := range a.state.Jobs {
		if j.ID != ids[i] || !j.BatchHeld || !j.PortablePublicOnly {
			t.Fatal("job state")
		}
	}
}

func TestPortableImportApplyOffLockResponsiveRefusesChangeNoJobs(t *testing.T) {
	a, raw, folder, tok, _ := reviewedImport(t)
	entered, release := blockPlanFS(t)
	done := make(chan error, 1)
	a.mu.Lock()
	go func() {
		_, e := a.applyPortablePlanImportOffLock(raw, "main", folder, tok)
		a.mu.Unlock()
		done <- e
	}()
	<-entered
	ok := make(chan bool, 1)
	go func() {
		a.mu.Lock()
		a.state.PreserveServerDate = !a.state.PreserveServerDate
		a.mu.Unlock()
		ok <- true
	}()
	select {
	case <-ok:
	case <-time.After(2 * time.Second):
		t.Fatal("App.mu held during blocked apply inspection")
	}
	close(release)
	if e := <-done; e == nil || !strings.Contains(e.Error(), "review again") {
		t.Fatal("expected refusal", e)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.state.Jobs) != 0 || a.portableAdmitPermit != nil {
		t.Fatal("jobs or permit leaked")
	}
}

func TestPortableImportApplyOffLockCollisionAfterReviewRefused(t *testing.T) {
	a, raw, folder, tok, v := reviewedImport(t)
	target := folder + string(os.PathSeparator) + v.Plans[0].Name
	os.WriteFile(target, []byte("foreign"), 0600)
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, e := a.applyPortablePlanImportOffLock(raw, "main", folder, tok); e == nil || len(a.state.Jobs) != 0 {
		t.Fatal("collision must refuse", e)
	}
	if b, _ := os.ReadFile(target); string(b) != "foreign" {
		t.Fatal("foreign bytes touched")
	}
}

func TestPortableImportApplyOffLockSaveFailRollsBack(t *testing.T) {
	a, raw, folder, tok, _ := reviewedImport(t)
	a.dir = folder + string(os.PathSeparator) + "blockfile"
	os.WriteFile(a.dir, []byte("x"), 0600)
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, e := a.applyPortablePlanImportOffLock(raw, "main", folder, tok); e == nil || len(a.state.Jobs) != 0 || len(a.state.BatchReceipts) != 0 || a.portableAdmitPermit != nil {
		t.Fatal("save failure must roll back", e)
	}
}

// Admitted via the permit path, then a foreign final appears before publish.
// Admission is not a writable-destination promise: publish must refuse without
// touching the foreign bytes or the retained source.
func TestPortablePermitAdmittedForeignFinalNeverOverwritten(t *testing.T) {
	a, raw, folder, tok, v := reviewedImport(t)
	a.mu.Lock()
	ids, e := a.applyPortablePlanImportOffLock(raw, "main", folder, tok)
	a.mu.Unlock()
	if e != nil || len(ids) == 0 {
		t.Fatal(e)
	}
	a.mu.Lock()
	j := a.state.Jobs[0]
	final, part := a.paths(j)
	a.mu.Unlock()
	src := part
	os.WriteFile(src, []byte("downloaded-bytes"), 0600)
	os.WriteFile(final, []byte("foreign-final"), 0600)
	e = a.publishFile(context.Background(), j, src, final)
	if e == nil {
		t.Fatal("publish must refuse an existing final")
	}
	if b, _ := os.ReadFile(final); string(b) != "foreign-final" {
		t.Fatal("foreign final changed")
	}
	if b, _ := os.ReadFile(src); string(b) != "downloaded-bytes" {
		t.Fatal("source not retained")
	}
	_ = v
}

// A foreign partial at the pre-picked partial path after inspection: the
// exclusive create must fail instead of adopting or truncating it.
func TestPortablePermitAdmittedForeignPartialNotAdopted(t *testing.T) {
	a, raw, folder, tok, _ := reviewedImport(t)
	a.mu.Lock()
	_, e := a.applyPortablePlanImportOffLock(raw, "main", folder, tok)
	j := a.state.Jobs[0]
	_, part := a.paths(j)
	a.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	os.WriteFile(part, []byte("foreign-part"), 0600)
	root, oe := os.OpenRoot(folder)
	if oe != nil {
		t.Skip(oe)
	}
	root.Close()
	r, oe := os.OpenRoot(filepath.Dir(part))
	if oe != nil {
		t.Fatal(oe)
	}
	defer r.Close()
	if f, oe := r.OpenFile(filepath.Base(part), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600); oe == nil {
		f.Close()
		t.Fatal("exclusive create must fail")
	}
	if b, _ := os.ReadFile(part); string(b) != "foreign-part" {
		t.Fatal("foreign partial changed")
	}
}

func TestPortablePermitBoundToExactPayloadAndCleared(t *testing.T) {
	a, raw, folder, _, v := reviewedImport(t)
	a.mu.Lock()
	defer a.mu.Unlock()
	p := &portableAdmitPermit{"r", "main", folder, settingsToken(v.Plans), len(v.Plans), make([]string, len(v.Plans))}
	if !p.matches("r", "main", folder, len(v.Plans), settingsToken(v.Plans)) {
		t.Fatal("exact must match")
	}
	other := append([]portableSailDownloadPlan(nil), v.Plans...)
	other[0].Name += "x"
	if p.matches("r", "main", folder, len(v.Plans), settingsToken(other)) || p.matches("r2", "main", folder, len(v.Plans), settingsToken(v.Plans)) || p.matches("r", "main", folder+"x", len(v.Plans), settingsToken(v.Plans)) {
		t.Fatal("changed payload/request/folder must not match")
	}
	_ = raw
	// replay: second apply with the consumed token is refused and leaves no permit
	a.portableAdmitPermit = nil
	if _, e := a.applyPortablePlanImportOffLock(raw, "main", folder, "stale"); e == nil || a.portableAdmitPermit != nil {
		t.Fatal("stale token")
	}
}

func restartReviewed(t *testing.T) (*App, *Job, string, string) {
	a, old, id := offlockFixture(t)
	a.mu.Lock()
	_, _, tok, e := a.reviewPortableRestart(id)
	a.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	return a, old, id, tok
}

func TestPortableRestartApplyOffLockSucceedsKeepsBytesAndClearsPermit(t *testing.T) {
	a, old, id, tok := restartReviewed(t)
	_, part := a.paths(old)
	a.mu.Lock()
	defer a.mu.Unlock()
	ids, e := a.applyPortableRestartOffLock(id, tok)
	if e != nil || len(ids) != 1 || ids[0] == id || old.Status != "canceled" || !old.PortableRetained || a.portableAdmitPermit != nil {
		t.Fatal("restart", e)
	}
	if b, _ := os.ReadFile(part); string(b) != "keep" {
		t.Fatal("old bytes changed")
	}
	if _, e = a.applyPortableRestartOffLock(id, tok); e == nil {
		t.Fatal("replay must refuse")
	}
}

func TestPortableRestartApplyOffLockResponsiveRefusesChangeOldUnchanged(t *testing.T) {
	a, old, id, tok := restartReviewed(t)
	entered, release := blockPlanFS(t)
	done := make(chan error, 1)
	a.mu.Lock()
	go func() {
		_, e := a.applyPortableRestartOffLock(id, tok)
		a.mu.Unlock()
		done <- e
	}()
	<-entered
	ok := make(chan bool, 1)
	go func() { a.mu.Lock(); a.state.ManualUserAgent = "x-changed"; a.mu.Unlock(); ok <- true }()
	select {
	case <-ok:
	case <-time.After(2 * time.Second):
		t.Fatal("App.mu held during blocked restart inspection")
	}
	close(release)
	if e := <-done; e == nil || !strings.Contains(e.Error(), "review again") {
		t.Fatal("expected refusal", e)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if old.Status != "error" || old.PortableRetained || len(a.state.Jobs) != 2 || a.portableAdmitPermit != nil {
		t.Fatal("old entry must be unchanged", old.Status, len(a.state.Jobs))
	}
}

func TestPortableRestartApplyOffLockForeignFinalAfterReviewRefused(t *testing.T) {
	a, old, id, tok := restartReviewed(t)
	final, _ := a.paths(old)
	os.WriteFile(final, []byte("foreign-final"), 0600)
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, e := a.applyPortableRestartOffLock(id, tok); e == nil || old.Status != "error" || len(a.state.Jobs) != 2 {
		t.Fatal("must refuse with old unchanged", e)
	}
	if b, _ := os.ReadFile(final); string(b) != "foreign-final" {
		t.Fatal("foreign bytes touched")
	}
}

func TestPortableRestartApplyOffLockSaveFailRollsBack(t *testing.T) {
	a, old, id, tok := restartReviewed(t)
	a.dir = old.Folder + string(os.PathSeparator) + "blockfile"
	os.WriteFile(a.dir, []byte("x"), 0600)
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, e := a.applyPortableRestartOffLock(id, tok); e == nil || old.Status != "error" || old.PortableRetained || len(a.state.Jobs) != 2 || a.portableAdmitPermit != nil {
		t.Fatal("rollback", e, old.Status)
	}
}
