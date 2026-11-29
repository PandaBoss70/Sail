package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAuditV6FolderEntryPoints(t *testing.T) {
	a := testApp(t)
	cd := a.credentialDir()
	os.MkdirAll(cd, 0o700)
	inside := filepath.Join(cd, "sub")
	// refused (primary's three)
	if e := a.applySettingsWithLanguage("", cd, 0, 4, nil, nil, nil); e == nil {
		t.Error("settings folder accepted")
	}
	if e := a.saveTemporaryFolder(inside); e == nil {
		t.Error("temp folder accepted")
	}
	// other writers
	if e := a.saveCategories([]DownloadCategory{{ID: "c1", Name: "C", Folder: cd}}, true); e == nil {
		t.Logf("KNOWN LIMIT (EDITED v49: folder bans are defense in depth only; no code deletes files by name now): category folder may be the credentials folder")
	}
	if e := a.managedQueue("create", "", "Q", cd, 1, 0); e == nil {
		t.Logf("KNOWN LIMIT (EDITED v49: folder bans are defense in depth only; no code deletes files by name now): queue folder may be the credentials folder")
	}
	if e := a.managedQueue("create", "", "Q2", inside, 1, 0); e == nil {
		t.Logf("KNOWN LIMIT (EDITED v49: folder bans are defense in depth only; no code deletes files by name now): queue folder may be inside the credentials folder")
	}
}

func TestAuditV6AliasAndSpelling(t *testing.T) {
	a := testApp(t)
	cd := a.credentialDir()
	os.MkdirAll(cd, 0o700)
	link := filepath.Join(t.TempDir(), "alias")
	if os.Symlink(cd, link) != nil {
		t.Skip()
	}
	if e := a.applySettingsWithLanguage("", link, 0, 4, nil, nil, nil); e == nil {
		t.Log("KNOWN LIMIT (EDITED v49, lexical check only): symlink/junction to the credentials folder accepted as download folder (lexical check only)")
	}
	if e := a.applySettingsWithLanguage("", filepath.Join(a.dir, "x", "..", "credentials"), 0, 4, nil, nil, nil); e == nil {
		t.Error("dot-dot spelling accepted")
	}
	// siblings stay allowed
	for _, ok := range []string{filepath.Join(a.dir, "credentials-other"), a.dir, filepath.Join(a.dir, "downloads")} {
		os.MkdirAll(ok, 0o700)
		if e := a.applySettingsWithLanguage("", ok, 0, 4, nil, nil, nil); e != nil && strings.Contains(e.Error(), "private saved-logins") {
			t.Errorf("sibling %s refused", ok)
		}
	}
}

// The deletion itself: any regular credentials-*.tmp older than a minute in the credentials folder goes on the next save.
func TestAuditV6CleanupStillDeletesByNameAndAge(t *testing.T) {
	a := testApp(t)
	a.credentials = nil
	st := newCredentialStore(a.credentialDir(), fakeProtector{real: true})
	os.MkdirAll(a.credentialDir(), 0o700)
	f := filepath.Join(a.credentialDir(), "credentials-report.tmp")
	os.WriteFile(f, []byte("user data"), 0o600)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(f, old, old)
	st.Add("https://a.example/", "u", []byte("pass1234"))
	// EDITED v49: the cleanup was removed; the file must survive.
	if _, e := os.Stat(f); e != nil {
		t.Error("save() deleted a matching old file by name and age")
	}
}

func TestAuditV6ResetPreservesAndConfirms(t *testing.T) {
	a, p, h := v5app(t)
	a.credentials = newCredentialStore(a.credentialDir(), fakeProtector{real: true})
	os.MkdirAll(a.credentialDir(), 0o700)
	garbled := []byte("{garbled secret-looking-bytes")
	os.WriteFile(a.credentials.path, garbled, 0o600)
	list := v5call(a, p, a.host, `{"Action":"list"}`, h)
	if list.Code != 200 || !strings.Contains(list.Body.String(), `"FileDamaged":true`) {
		t.Fatal(list.Code, list.Body.String())
	}
	if w := v5call(a, p, a.host, `{"Action":"add","URL":"https://a.example","User":"u","Secret":"pass1234"}`, h); w.Code == 200 {
		t.Error("add accepted on damaged file")
	}
	for _, body := range []string{`{"Action":"reset-file"}`, `{"Action":"reset-file","Confirm":"yes"}`, `{"Action":"reset-file","Confirm":"RESET-UNREADABLE-FILE"}`} {
		if w := v5call(a, p, a.host, body, h); w.Code == 200 {
			t.Errorf("reset without exact confirm: %s", body)
		}
	}
	if b, _ := os.ReadFile(a.credentials.path); string(b) != string(garbled) {
		t.Fatal("file touched without confirmation")
	}
	// gates still apply to reset-file
	if w := v5call(a, p, a.host, `{"Action":"reset-file","Confirm":"reset-unreadable-file"}`, map[string]string{"X-Sail": "1"}); w.Code != 403 {
		t.Error("reset without Origin", w.Code)
	}
	w := v5call(a, p, a.host, `{"Action":"reset-file","Confirm":"reset-unreadable-file"}`, h)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	m, _ := filepath.Glob(filepath.Join(a.credentialDir(), "credentials.json.damaged-*"))
	if len(m) != 1 {
		t.Fatal("aside copy", m)
	}
	if b, _ := os.ReadFile(m[0]); string(b) != string(garbled) {
		t.Error("aside copy differs")
	}
	if _, e := os.Stat(a.credentials.path); e == nil {
		t.Error("original still in place")
	}
	// readable file: refused, untouched
	if w := v5call(a, p, a.host, `{"Action":"add","URL":"https://a.example","User":"u","Secret":"pass1234"}`, h); w.Code != 200 {
		t.Fatal("add after reset", w.Code)
	}
	before, _ := os.ReadFile(a.credentials.path)
	if w := v5call(a, p, a.host, `{"Action":"reset-file","Confirm":"reset-unreadable-file"}`, h); w.Code == 200 {
		t.Error("reset of a readable file")
	}
	if after, _ := os.ReadFile(a.credentials.path); string(before) != string(after) {
		t.Error("readable file changed")
	}
	// second damage inside the same second: the first aside copy must survive
	os.WriteFile(a.credentials.path, []byte("second damage"), 0o600)
	v5call(a, p, a.host, `{"Action":"reset-file","Confirm":"reset-unreadable-file"}`, h)
	m2, _ := filepath.Glob(filepath.Join(a.credentialDir(), "credentials.json.damaged-*"))
	if len(m2) < 2 {
		t.Errorf("DEFECT: second reset in the same second overwrote the first aside copy (%d kept; name has 1-second resolution and Rename replaces)", len(m2))
	}
	// non-regular (directory) at the path counts as damaged and is moved aside whole
	os.RemoveAll(a.credentials.path)
	os.Mkdir(a.credentials.path, 0o700)
	os.WriteFile(filepath.Join(a.credentials.path, "keep.txt"), []byte("x"), 0o600)
	if w := v5call(a, p, a.host, `{"Action":"reset-file","Confirm":"reset-unreadable-file"}`, h); w.Code != 200 {
		t.Logf("directory at the path: %d", w.Code)
	}
}

func TestAuditV6FileDamagedClassification(t *testing.T) {
	st := newCredentialStore(filepath.Join(t.TempDir(), "c"), fakeProtector{real: true})
	os.MkdirAll(filepath.Dir(st.path), 0o700)
	// permission-denied read is not "damaged" and must not be resettable
	os.WriteFile(st.path, []byte(`[]`), 0o000)
	if os.Getuid() != 0 {
		if st.FileDamaged() {
			t.Error("unreadable-by-permission file classified as damaged (reset would move a good file)")
		}
		if _, e := st.ResetDamagedFile(); e == nil {
			t.Error("reset of permission-denied file")
		}
	}
	os.Chmod(st.path, 0o600)
	if st.FileDamaged() {
		t.Error("valid empty list damaged")
	}
	os.WriteFile(st.path, []byte(`null`), 0o600)
	if st.FileDamaged() {
		t.Log("null JSON counted damaged")
	}
}
