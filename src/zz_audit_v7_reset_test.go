package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var past = time.Now().Add(-48 * time.Hour)

func v7store(t *testing.T) *credentialStore {
	d := filepath.Join(t.TempDir(), "c")
	os.MkdirAll(d, 0o700)
	return newCredentialStore(d, fakeProtector{real: true})
}

func TestAuditV7NoDeletionAnywhere(t *testing.T) {
	st := v7store(t)
	dir := filepath.Dir(st.path)
	user := []string{"credentials-report.tmp", "credentials.json.damaged-20200101T000000", "credentials-x.tmp.keep", "notes.txt"}
	for _, n := range user {
		p := filepath.Join(dir, n)
		os.WriteFile(p, []byte("user "+n), 0o600)
		old := make([]byte, 0)
		_ = old
		os.Chtimes(p, past, past)
	}
	for i := 0; i < 5; i++ {
		st.Add("https://a"+string(rune('a'+i))+".example/", "u", []byte("pass1234"))
	}
	l, _ := st.List()
	st.Delete(l[0].ID)
	st.RemoveDamaged()
	for _, n := range user {
		if b, e := os.ReadFile(filepath.Join(dir, n)); e != nil || string(b) != "user "+n {
			t.Errorf("%s lost or changed", n)
		}
	}
	if st.OrphanTemps() != 1 {
		t.Errorf("OrphanTemps counted %d", st.OrphanTemps())
	}
	// no temp left by successful saves
	m, _ := filepath.Glob(filepath.Join(dir, "credentials-*.tmp"))
	if len(m) != 1 {
		t.Errorf("temps %v", m)
	}
}

func TestAuditV7ResetNoClobberAndContents(t *testing.T) {
	st := v7store(t)
	dir := filepath.Dir(st.path)
	var want []string
	for i := 0; i < 5; i++ {
		c := strings.Repeat("x", i+1) + "{bad"
		os.WriteFile(st.path, []byte(c), 0o600)
		name, e := st.ResetDamagedFile()
		if e != nil {
			t.Fatal(i, e)
		}
		if _, e := os.Stat(st.path); e == nil {
			t.Fatal("original remains")
		}
		b, _ := os.ReadFile(filepath.Join(dir, name))
		if string(b) != c {
			t.Errorf("backup %s content %q want %q", name, b, c)
		}
		want = append(want, c)
	}
	m, _ := filepath.Glob(filepath.Join(dir, "credentials.json.damaged-*"))
	if len(m) != 5 {
		t.Errorf("%d backups, want 5", len(m))
	}
	// pre-existing backups with the same names are never overwritten
	pre := st.path + ".damaged-20990101T000000"
	os.WriteFile(pre, []byte("precious"), 0o600)
	os.WriteFile(st.path, []byte("{bad"), 0o600)
	st.ResetDamagedFile()
	if b, _ := os.ReadFile(pre); string(b) != "precious" {
		t.Error("pre-existing file touched")
	}
}

func TestAuditV7ResetConcurrentAndRefusals(t *testing.T) {
	st := v7store(t)
	dir := filepath.Dir(st.path)
	os.WriteFile(st.path, []byte("{bad"), 0o600)
	var wg sync.WaitGroup
	res := make([]error, 8)
	for i := range res {
		wg.Add(1)
		go func(i int) { defer wg.Done(); _, res[i] = st.ResetDamagedFile() }(i)
	}
	wg.Wait()
	ok := 0
	for _, e := range res {
		if e == nil {
			ok++
		}
	}
	m, _ := filepath.Glob(filepath.Join(dir, "credentials.json.damaged-*"))
	if ok != 1 || len(m) != 1 {
		t.Errorf("ok=%d backups=%d (a second reset must find nothing damaged)", ok, len(m))
	}
	// readable file and missing file refused, no placeholder left
	for _, setup := range []func(){func() { os.WriteFile(st.path, []byte("[]"), 0o600) }, func() { os.Remove(st.path) }} {
		setup()
		before, _ := filepath.Glob(filepath.Join(dir, "credentials.json.damaged-*"))
		if _, e := st.ResetDamagedFile(); e == nil {
			t.Error("reset of undamaged state")
		}
		after, _ := filepath.Glob(filepath.Join(dir, "credentials.json.damaged-*"))
		if len(before) != len(after) {
			t.Error("placeholder left behind on refusal")
		}
	}
}

// Failure handling: rename fails -> placeholder removed, original intact. A directory at the path is "damaged" but
// cannot be renamed over the reserved file.
func TestAuditV7ResetFailurePaths(t *testing.T) {
	st := v7store(t)
	dir := filepath.Dir(st.path)
	os.Mkdir(st.path, 0o700)
	os.WriteFile(filepath.Join(st.path, "keep"), []byte("k"), 0o600)
	if !st.FileDamaged() {
		t.Fatal("directory not classified damaged")
	}
	_, e := st.ResetDamagedFile()
	m, _ := filepath.Glob(filepath.Join(dir, "credentials.json.damaged-*"))
	// EDITED v51 (implementer): a non-regular item is deliberately NOT moved; it is reported as manual recovery.
	if e == nil || !st.NeedsManualRecovery() {
		t.Error("directory at the path must be refused and flagged for manual recovery")
	}
	if _, se := os.Stat(filepath.Join(st.path, "keep")); se != nil {
		t.Error("original directory must stay intact")
	}
	if len(m) != 0 && e != nil {
		t.Error("placeholder left after failed reset")
	}
	if b, _ := os.ReadFile(filepath.Join(st.path, "keep")); string(b) != "k" {
		t.Error("directory content changed")
	}
	// unwritable folder
	if os.Getuid() != 0 {
		os.RemoveAll(st.path)
		os.WriteFile(st.path, []byte("{bad"), 0o600)
		os.Chmod(dir, 0o500)
		_, e := st.ResetDamagedFile()
		os.Chmod(dir, 0o700)
		if e == nil {
			t.Error("reset in read-only folder succeeded")
		}
		if b, _ := os.ReadFile(st.path); string(b) != "{bad" {
			t.Error("original changed on failure")
		}
	}
}
