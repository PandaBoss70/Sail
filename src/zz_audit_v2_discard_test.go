package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func auditDiscardReview(t *testing.T) (*App, *Job, string, string, string) {
	// Preserved audit fixture: exercises the parked primitive under test-only enablement.
	enableDiscard(t)
	a, old, _, part, rest := retainedFixture(t)
	seg := part + ".segment-0"
	_ = rest
	a.mu.Lock()
	v, e := a.reviewPortableDiscard(old.ID)
	a.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	return a, old, part, seg, v.Token
}

func TestAuditDiscardAdversarial(t *testing.T) {
	// 1. same-name replacement (new inode, same size, same mtime) before apply
	a, old, part, _, tok := auditDiscardReview(t)
	st, _ := os.Lstat(part)
	os.Remove(part)
	os.WriteFile(part, make([]byte, st.Size()), 0600)
	os.Chtimes(part, st.ModTime(), st.ModTime())
	a.mu.Lock()
	rem, e := a.applyPortableDiscard(old.ID, tok)
	a.mu.Unlock()
	_, ex := os.Lstat(part)
	t.Logf("1 same-size same-mtime new inode: err=%v removed=%v stillThere=%v retained=%v", e, rem, ex == nil, old.PortableRetained)

	// 2. folder replaced by symlink to a decoy dir holding same-named files
	a, old, part, seg, tok := auditDiscardReview(t)
	dir := filepath.Dir(part)
	decoy := t.TempDir()
	for _, p := range []string{part, seg} {
		b, _ := os.ReadFile(p)
		os.WriteFile(filepath.Join(decoy, filepath.Base(p)), b, 0600)
	}
	moved := dir + ".moved"
	os.Rename(dir, moved)
	os.Symlink(decoy, dir)
	a.mu.Lock()
	rem, e = a.applyPortableDiscard(old.ID, tok)
	a.mu.Unlock()
	_, ex = os.Lstat(filepath.Join(decoy, filepath.Base(part)))
	t.Logf("2 folder swapped to symlink with decoys: err=%v removed=%v decoyIntact=%v", e, rem, ex == nil)

	// 3. hardlink swap: same inode kept under the name (identity matches) -> expected removal
	a, old, part, seg, tok = auditDiscardReview(t)
	extra := part + ".hl"
	os.Link(part, extra)
	a.mu.Lock()
	rem, e = a.applyPortableDiscard(old.ID, tok)
	a.mu.Unlock()
	_, ex = os.Lstat(extra)
	t.Logf("3 extra hardlink: err=%v removed=%d otherLinkSurvives=%v retained=%v", e, len(rem), ex == nil, old.PortableRetained)
	_ = seg

	// 4. save failure after deletion: honesty of error + state
	a, old, part, seg, tok = auditDiscardReview(t)
	a.dir = filepath.Join(filepath.Dir(part), "blockfile")
	os.WriteFile(a.dir, []byte("x"), 0600)
	a.mu.Lock()
	rem, e = a.applyPortableDiscard(old.ID, tok)
	a.mu.Unlock()
	_, e1 := os.Lstat(part)
	_, e2 := os.Lstat(seg)
	t.Logf("4 save failure: err=%q removedReturned=%d partGone=%v segGone=%v retained=%v", e, len(rem), os.IsNotExist(e1), os.IsNotExist(e2), old.PortableRetained)
	a.mu.Lock()
	_, e = a.reviewPortableDiscard(old.ID)
	t.Logf("  re-review after that: %v", e)
	a.mu.Unlock()

	// 5. wrong/replayed token and expiry
	a, old, _, _, tok = auditDiscardReview(t)
	a.mu.Lock()
	_, e = a.applyPortableDiscard(old.ID, "bad")
	_, e2x := a.applyPortableDiscard(old.ID, tok)
	_, e3 := a.applyPortableDiscard(old.ID, tok)
	a.mu.Unlock()
	t.Logf("5 bad token=%v; exact after bad=%v; replay=%v", e, e2x, e3)
	a, old, _, _, tok = auditDiscardReview(t)
	a.portableDiscardReview.Expires = time.Now().Add(-time.Second)
	a.mu.Lock()
	_, e = a.applyPortableDiscard(old.ID, tok)
	a.mu.Unlock()
	t.Logf("  expired: %v", e)

	// 6. forgot-then-discard: flag false -> no path
	a, old, _, _, tok = auditDiscardReview(t)
	paths, _ := a.inspectPortableRetained(old)
	ft := settingsToken([]interface{}{old, paths})
	a.mu.Lock()
	fe := a.forgetPortableRetained(old.ID, ft)
	_, e = a.applyPortableDiscard(old.ID, tok)
	_, e2x = a.reviewPortableDiscard(old.ID)
	a.mu.Unlock()
	t.Logf("6 forget then discard: forget=%v apply=%v review=%v", fe, e, e2x)

	// 7. new segment after review
	a, old, part, _, tok = auditDiscardReview(t)
	os.WriteFile(part+".segment-9", []byte("new"), 0600)
	a.mu.Lock()
	rem, e = a.applyPortableDiscard(old.ID, tok)
	a.mu.Unlock()
	_, ex2 := os.Lstat(part)
	t.Logf("7 new segment after review: err=%v removed=%d partKept=%v retained=%v", e, len(rem), ex2 == nil, old.PortableRetained)
}
