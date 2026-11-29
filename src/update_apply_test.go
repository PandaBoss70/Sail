//go:build apply_parked

// PARKED: unsafe apply/rollback helper. Excluded from every normal build and test run.
// The audit regressions in zz_audit_v2_apply_test.go document known defects (stage swap after hash,
// unauthenticated record, symlink tmp, orphans, no downgrade authority, no directory fsync).
// Do not wire until a signed-provenance, owned-install, file-identity design exists.

package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Temp-dir Linux tests of the apply/rollback logic. They are NOT evidence of Windows behavior.

var errCrash = errors.New("simulated stop")

// faultFS stops the "process" at the nth mutating call: that call and every later one fails.
type faultFS struct {
	osApplyFS
	stopAt, n int
	dead      bool
}

func (f *faultFS) tick() error {
	if f.dead {
		return errCrash
	}
	f.n++
	if f.stopAt > 0 && f.n == f.stopAt {
		f.dead = true
		return errCrash
	}
	return nil
}
func (f *faultFS) Rename(a, b string) error {
	if e := f.tick(); e != nil {
		return e
	}
	return f.osApplyFS.Rename(a, b)
}
func (f *faultFS) Remove(p string) error {
	if e := f.tick(); e != nil {
		return e
	}
	return f.osApplyFS.Remove(p)
}
func (f *faultFS) CreateExclusive(p string, r io.Reader) (string, int64, error) {
	if e := f.tick(); e != nil {
		return "", 0, e
	}
	return f.osApplyFS.CreateExclusive(p, r)
}
func (f *faultFS) WriteDurable(p string, b []byte) error {
	if e := f.tick(); e != nil {
		return e
	}
	return f.osApplyFS.WriteDurable(p, b)
}
func (f *faultFS) HashFile(p string) (string, int64, []byte, error) {
	if f.dead {
		return "", 0, nil, errCrash
	}
	return f.osApplyFS.HashFile(p)
}

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

type applyEnv struct {
	dir, rec, zip string
	oldExe        []byte
	newExe        []byte
	keys          []ed25519.PublicKey
}

func newApplyEnv(t *testing.T) *applyEnv {
	pub, priv, _ := ed25519.GenerateKey(nil)
	dir := t.TempDir()
	old := append(fakePE("x64"), []byte("OLD")...)
	if e := os.WriteFile(filepath.Join(dir, "Sail.exe"), old, 0o755); e != nil {
		t.Fatal(e)
	}
	z := signedUpdate(t, priv, nil) // program = fakePE("x64"), version 0.7.2
	return &applyEnv{dir: dir, rec: filepath.Join(t.TempDir(), "recovery.json"), zip: z, oldExe: old, newExe: fakePE("x64"), keys: []ed25519.PublicKey{pub}}
}

func (e *applyEnv) stage(t *testing.T, fs applyFS) (*updateRecord, error) {
	return stageVerifiedUpdate(fs, e.rec, e.zip, e.dir, "0.7.1", "guest", "x64", e.keys)
}
func (e *applyEnv) live(t *testing.T) []byte {
	b, _ := os.ReadFile(filepath.Join(e.dir, "Sail.exe"))
	return b
}
func listDir(t *testing.T, d string) []string {
	es, _ := os.ReadDir(d)
	var n []string
	for _, x := range es {
		n = append(n, x.Name())
	}
	return n
}

func TestApplyAndRollbackHappyPath(t *testing.T) {
	e := newApplyEnv(t)
	r, err := e.stage(t, osApplyFS{})
	if err != nil {
		t.Fatal(err)
	}
	if err := applyUpdate(osApplyFS{}, e.rec, r, "guest", "x64"); err != nil {
		t.Fatal(err)
	}
	if sha(e.live(t)) != sha(e.newExe) {
		t.Fatal("new not in place")
	}
	if err := rollbackUpdate(osApplyFS{}, e.rec, r); err != nil {
		t.Fatal(err)
	}
	if sha(e.live(t)) != sha(e.oldExe) {
		t.Fatal("old not restored")
	}
	var saved updateRecord
	b, _ := os.ReadFile(e.rec)
	json.Unmarshal(b, &saved)
	if saved.State != "rolled-back" || saved.Edition != "guest" || saved.Arch != "x64" || saved.Version != "0.7.2" {
		t.Fatalf("record %+v", saved)
	}
	// only owned names exist besides Sail.exe
	for _, n := range listDir(t, e.dir) {
		if n != "Sail.exe" && n != "Sail.exe.rb-"+r.ID {
			t.Errorf("unexpected file %s", n)
		}
	}
}

// Stop at every mutating step of stage+apply; recovery must always leave exactly the old or the
// new program in place, never neither, and never an unknown file.
func TestApplyStopAtEveryStepRecoversToOldOrNew(t *testing.T) {
	total := 0
	{
		e := newApplyEnv(t)
		f := &faultFS{}
		r, _ := e.stage(t, f)
		applyUpdate(f, e.rec, r, "guest", "x64")
		total = f.n
	}
	if total < 6 {
		t.Fatal("too few steps counted", total)
	}
	for n := 1; n <= total; n++ {
		e := newApplyEnv(t)
		f := &faultFS{stopAt: n}
		r, err := e.stage(t, f)
		if err == nil {
			applyUpdate(f, e.rec, r, "guest", "x64")
		}
		b, rerr := os.ReadFile(e.rec)
		if rerr != nil { // stopped before any record existed: nothing may have changed
			if sha(e.live(t)) != sha(e.oldExe) {
				t.Fatalf("stop %d: no record but program changed", n)
			}
			continue
		}
		var saved updateRecord
		json.Unmarshal(b, &saved)
		which, err := recoverUpdate(osApplyFS{}, e.rec, &saved)
		if err != nil {
			t.Fatalf("stop %d: recover: %v", n, err)
		}
		got := sha(e.live(t))
		if which == "old" && got != sha(e.oldExe) || which == "new" && got != sha(e.newExe) {
			t.Fatalf("stop %d: %s but live hash %s", n, which, got)
		}
		// recovery to "new" can still be rolled back
		if which == "new" {
			if err := rollbackUpdate(osApplyFS{}, e.rec, &saved); err != nil {
				t.Fatalf("stop %d: rollback after recovery: %v", n, err)
			}
		}
	}
}

func TestApplyRefusals(t *testing.T) {
	t.Run("tampered staged file", func(t *testing.T) {
		e := newApplyEnv(t)
		r, _ := e.stage(t, osApplyFS{})
		os.WriteFile(r.staged(), append(fakePE("x64"), 'X'), 0o755)
		if err := applyUpdate(osApplyFS{}, e.rec, r, "guest", "x64"); err == nil || sha(e.live(t)) != sha(e.oldExe) {
			t.Fatal("tampered stage applied", err)
		}
	})
	t.Run("non-PE staged with matching record", func(t *testing.T) {
		e := newApplyEnv(t)
		r, _ := e.stage(t, osApplyFS{})
		junk := []byte("plain text, same record hash forged")
		os.WriteFile(r.staged(), junk, 0o755)
		r.NewSHA, r.NewSize = sha(junk), int64(len(junk))
		if err := applyUpdate(osApplyFS{}, e.rec, r, "guest", "x64"); err == nil || sha(e.live(t)) != sha(e.oldExe) {
			t.Fatal("non-PE applied", err)
		}
	})
	t.Run("installed program changed", func(t *testing.T) {
		e := newApplyEnv(t)
		r, _ := e.stage(t, osApplyFS{})
		os.WriteFile(filepath.Join(e.dir, "Sail.exe"), []byte("someone else"), 0o755)
		if err := applyUpdate(osApplyFS{}, e.rec, r, "guest", "x64"); err == nil {
			t.Fatal("applied over a changed program")
		}
	})
	t.Run("existing backup never overwritten", func(t *testing.T) {
		e := newApplyEnv(t)
		r, _ := e.stage(t, osApplyFS{})
		os.WriteFile(r.backup(), []byte("unrelated"), 0o600)
		if err := applyUpdate(osApplyFS{}, e.rec, r, "guest", "x64"); err == nil {
			t.Fatal("applied with a backup in the way")
		}
		if b, _ := os.ReadFile(r.backup()); string(b) != "unrelated" || sha(e.live(t)) != sha(e.oldExe) {
			t.Fatal("touched")
		}
	})
	t.Run("edition and arch", func(t *testing.T) {
		e := newApplyEnv(t)
		r, _ := e.stage(t, osApplyFS{})
		if applyUpdate(osApplyFS{}, e.rec, r, "owner", "x64") == nil || applyUpdate(osApplyFS{}, e.rec, r, "guest", "x86") == nil {
			t.Fatal("edition/arch mismatch applied")
		}
	})
	t.Run("record paths cannot leave the owned set", func(t *testing.T) {
		e := newApplyEnv(t)
		r, _ := e.stage(t, osApplyFS{})
		for _, mod := range []func(*updateRecord){
			func(x *updateRecord) { x.ID = "../../etc/passwd" },
			func(x *updateRecord) { x.ID = "ZZZZZZZZZZZZZZZZ" },
			func(x *updateRecord) { x.InstallDir = "relative" },
			func(x *updateRecord) { x.InstallDir = e.dir + "/../" + filepath.Base(e.dir) },
			func(x *updateRecord) { x.OldSHA = "zz" },
		} {
			c := *r
			mod(&c)
			if applyUpdate(osApplyFS{}, e.rec, &c, "guest", "x64") == nil || rollbackUpdate(osApplyFS{}, e.rec, &c) == nil {
				t.Fatal("bad record accepted")
			}
			if _, err := recoverUpdate(osApplyFS{}, e.rec, &c); err == nil {
				t.Fatal("bad record recovered")
			}
		}
	})
	t.Run("symlink live program refused", func(t *testing.T) {
		e := newApplyEnv(t)
		r, _ := e.stage(t, osApplyFS{})
		os.Remove(filepath.Join(e.dir, "Sail.exe"))
		os.WriteFile(filepath.Join(e.dir, "real"), e.oldExe, 0o755)
		if os.Symlink(filepath.Join(e.dir, "real"), filepath.Join(e.dir, "Sail.exe")) != nil {
			t.Skip("no symlinks")
		}
		if applyUpdate(osApplyFS{}, e.rec, r, "guest", "x64") == nil {
			t.Fatal("symlinked program replaced")
		}
	})
	t.Run("rollback refuses unknown live and missing backup", func(t *testing.T) {
		e := newApplyEnv(t)
		r, _ := e.stage(t, osApplyFS{})
		if applyUpdate(osApplyFS{}, e.rec, r, "guest", "x64") != nil {
			t.Fatal("apply")
		}
		os.WriteFile(r.backup(), []byte("changed backup"), 0o600)
		if rollbackUpdate(osApplyFS{}, e.rec, r) == nil {
			t.Fatal("rolled back to a changed backup")
		}
		os.Remove(r.backup())
		if rollbackUpdate(osApplyFS{}, e.rec, r) == nil {
			t.Fatal("rolled back without a backup")
		}
		if sha(e.live(t)) != sha(e.newExe) {
			t.Fatal("live changed by a refused rollback")
		}
	})
}

func TestStageRefusesOverwriteAndChangedZip(t *testing.T) {
	e := newApplyEnv(t)
	// a pre-existing file at the staged name is never overwritten: a random id makes a clash
	// effectively impossible, so simulate by occupying every name through CreateExclusive directly
	p := filepath.Join(e.dir, "taken")
	os.WriteFile(p, []byte("x"), 0o600)
	if _, _, err := (osApplyFS{}).CreateExclusive(p, io.LimitReader(zeroReader{}, 5)); err == nil {
		t.Fatal("exclusive create overwrote")
	}
	if b, _ := os.ReadFile(p); string(b) != "x" {
		t.Fatal("clobbered")
	}
	// unsigned ZIP never stages
	_, priv, _ := ed25519.GenerateKey(nil)
	_ = priv
	e.zip = signedUpdate(t, nil, nil)
	if _, err := e.stage(t, osApplyFS{}); err == nil {
		t.Fatal("unsigned staged")
	}
	if got := listDir(t, e.dir); len(got) != 2 { // Sail.exe and "taken"
		t.Fatalf("stray files %v", got)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func TestProductionCannotReachApplyWithoutKey(t *testing.T) {
	if len(updatePublisherKeys) != 0 {
		t.Fatal("trust root must stay empty")
	}
	e := newApplyEnv(t)
	if _, err := stageVerifiedUpdate(osApplyFS{}, e.rec, e.zip, e.dir, "0.7.1", "guest", "x64", updatePublisherKeys); err == nil {
		t.Fatal("staged with the empty production trust root")
	}
}
