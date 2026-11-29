//go:build apply_parked

// PARKED: unsafe apply/rollback helper. Excluded from every normal build and test run.
// The audit regressions in zz_audit_v2_apply_test.go document known defects (stage swap after hash,
// unauthenticated record, symlink tmp, orphans, no downgrade authority, no directory fsync).
// Do not wire until a signed-provenance, owned-install, file-identity design exists.

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// swapFS runs a hook right after the Nth HashFile of a given path returns.
type swapFS struct {
	osApplyFS
	path string
	hook func()
	done bool
}

func (s *swapFS) HashFile(p string) (string, int64, []byte, error) {
	a, b, c, e := s.osApplyFS.HashFile(p)
	if p == s.path && !s.done {
		s.done = true
		s.hook()
	}
	return a, b, c, e
}

// A1: the record is plain JSON with no tie to the signed ZIP. A record naming any directory, any
// staged file and its hash is applied. Authority comes only from whoever can write the record and
// the install dir.
func TestAuditRecordNotBoundToSignature(t *testing.T) {
	dir := t.TempDir()
	rec := filepath.Join(t.TempDir(), "r.json")
	old := append(fakePE("x64"), []byte("OLD")...)
	evil := append(fakePE("x64"), []byte("EVIL-UNSIGNED")...)
	os.WriteFile(filepath.Join(dir, "Sail.exe"), old, 0o755)
	r := &updateRecord{ID: "0123456789abcdef", InstallDir: dir, OldSHA: sha(old), NewSHA: sha(evil), NewSize: int64(len(evil)), Version: "9.9.9", Edition: "guest", Arch: "x64"}
	os.WriteFile(r.staged(), evil, 0o755)
	b, _ := json.Marshal(r)
	os.WriteFile(rec, b, 0o600)
	var back updateRecord
	json.Unmarshal(b, &back)
	if e := applyUpdate(osApplyFS{}, rec, &back, "guest", "x64"); e != nil {
		t.Skip("apply refused:", e)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "Sail.exe"))
	if string(got) == string(evil) {
		t.Fatal("DEFECT: hand-written record with no signature and no ZIP was applied to an arbitrary dir (no record authentication, InstallDir not tied to running exe)")
	}
}

// A2: staged file swapped between its hash check and the rename. Expected safe: ends on old.
func TestAuditStagedSwapAfterHash(t *testing.T) {
	e := newApplyEnv(t)
	r, err := e.stage(t, osApplyFS{})
	if err != nil {
		t.Fatal(err)
	}
	evil := append(fakePE("x64"), []byte("SWAPPED")...)
	fs := &swapFS{path: r.staged(), hook: func() { os.WriteFile(r.staged(), evil, 0o755) }}
	err = applyUpdate(fs, e.rec, r, "guest", "x64")
	if sha(e.live(t)) == sha(evil) {
		t.Fatal("swapped file stayed live", err)
	}
	if sha(e.live(t)) != sha(e.oldExe) {
		t.Fatal("not restored to old", err)
	}
}

// A3: live program swapped after its hash check. The foreign file becomes the "backup".
func TestAuditLiveSwapAfterHashBecomesBackup(t *testing.T) {
	e := newApplyEnv(t)
	r, _ := e.stage(t, osApplyFS{})
	other := append(fakePE("x64"), []byte("USER-REPLACED")...)
	fs := &swapFS{path: r.live(), hook: func() { os.WriteFile(r.live(), other, 0o755) }}
	err := applyUpdate(fs, e.rec, r, "guest", "x64")
	bs, _ := os.ReadFile(r.backup())
	if err == nil && sha(bs) != r.OldSHA {
		t.Errorf("DEFECT: apply reported success while the saved backup is not the verified old program; rollback will refuse (%v)", rollbackUpdate(osApplyFS{}, e.rec, r))
	}
}

// B: orphaned owned file when the record write is where the stop happens (and no cleanup path exists).
func TestAuditOrphanStagedAfterStop(t *testing.T) {
	e := newApplyEnv(t)
	f := &faultFS{stopAt: 2} // 1 = CreateExclusive, 2 = WriteDurable
	_, err := e.stage(t, f)
	if err == nil {
		t.Fatal("expected stop")
	}
	var left []string
	for _, n := range listDir(t, e.dir) {
		if strings.Contains(n, ".new-") {
			left = append(left, n)
		}
	}
	t.Logf("leftover after stage failure at record write (Remove also stopped by the fault): %v", left)
	// process died: no record, staged file stays. Is there any function that can clean it by pattern?
	if len(left) > 0 {
		if _, e2 := os.Stat(e.rec); e2 != nil {
			t.Log("NOTE: owned .new-<id> file with no record; no recovery entry point can discover it")
		}
	}
}

// C: record temp file is opened with O_TRUNC and follows a symlink.
func TestAuditRecordTmpFollowsSymlink(t *testing.T) {
	d := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim.txt")
	os.WriteFile(victim, []byte("KEEP"), 0o600)
	rec := filepath.Join(d, "recovery.json")
	if os.Symlink(victim, rec+".tmp") != nil {
		t.Skip()
	}
	osApplyFS{}.WriteDurable(rec, []byte("{}"))
	b, _ := os.ReadFile(victim)
	if string(b) != "KEEP" {
		t.Error("DEFECT: WriteDurable wrote through a symlink at <record>.tmp")
	}
}

// F: HashFile ignores everything past updateMaxProgram+4097 bytes; two different large files hash equal.
func TestAuditHashPrefixOnlyForOversize(t *testing.T) {
	d := t.TempDir()
	mk := func(name string, tail byte) string {
		p := filepath.Join(d, name)
		f, _ := os.Create(p)
		f.Truncate(updateMaxProgram + 8192)
		f.WriteAt([]byte{tail}, updateMaxProgram+8000)
		f.Close()
		return p
	}
	a, _, _, _ := osApplyFS{}.HashFile(mk("a", 1))
	b, _, _, _ := osApplyFS{}.HashFile(mk("b", 2))
	if a == b {
		t.Error("DEFECT (low): oversize files differing only past the read limit hash equal; no size cap error")
	}
}

// G: recovery with live missing, backup missing, staged present and valid: refuses (safe) but leaves
// the user with no program. Documents the state.
func TestAuditRecoverNoLiveNoBackup(t *testing.T) {
	e := newApplyEnv(t)
	r, _ := e.stage(t, osApplyFS{})
	os.Remove(r.live())
	_, err := recoverUpdate(osApplyFS{}, e.rec, r)
	_, se := os.Stat(r.staged())
	t.Logf("recover err=%v stagedStillThere=%v", err, se == nil)
	if err == nil {
		t.Error("expected refusal")
	}
}

// H: apply with record whose Version is older than/equal to the running one is not checked at apply.
func TestAuditApplyNoVersionRecheck(t *testing.T) {
	e := newApplyEnv(t)
	r, _ := e.stage(t, osApplyFS{})
	r.Version = "0.0.1"
	if err := applyUpdate(osApplyFS{}, e.rec, r, "guest", "x64"); err == nil {
		t.Log("NOTE: apply has no version/downgrade input at all; version in the record is informational")
	}
}
