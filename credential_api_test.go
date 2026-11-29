package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func credCall(a *App, body, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/credentials", strings.NewReader(body))
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	a.credentialAPI(w, r)
	return w
}

func TestCredentialAPI(t *testing.T) {
	a := testApp(t)
	// Unavailable off Windows with the real protector.
	if w := credCall(a, `{"Action":"list"}`, "http://"+a.host); w.Code != 501 {
		t.Fatal("expected unavailable", w.Code)
	}
	a.credentials = newCredentialStore(t.TempDir(), fakeProtector{real: true})
	if w := credCall(a, `{"Action":"list"}`, "http://evil"); w.Code != 403 {
		t.Fatal("origin", w.Code)
	}
	o := "http://" + a.host
	w := credCall(a, `{"Action":"add","URL":"https://example.com","User":"bob","Secret":"s3cretPASS"}`, o)
	if w.Code != 200 || strings.Contains(w.Body.String(), "s3cretPASS") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := credCall(a, `{"Action":"add","URL":"http://example.com","User":"bob","Secret":"s3cretPASS"}`, o); w.Code != 400 || strings.Contains(w.Body.String(), "s3cretPASS") {
		t.Fatal("cleartext origin must be refused", w.Code)
	}
	l := credCall(a, `{"Action":"list"}`, o)
	if l.Code != 200 || strings.Contains(l.Body.String(), "s3cretPASS") || !strings.Contains(l.Body.String(), "bob") {
		t.Fatal(l.Body.String())
	}
	if w := credCall(a, `{"Action":"delete","ID":"nope"}`, o); w.Code != http.StatusBadRequest {
		t.Fatal("delete unknown", w.Code)
	}
	if w := credCall(a, `{"Action":"remove-damaged"}`, o); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := credCall(a, `{"Action":"list","Extra":1}`, o); w.Code != 400 {
		t.Fatal("unknown field")
	}
}

func TestCredentialAPIResetCorruptFile(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	a.credentials = newCredentialStore(dir, fakeProtector{real: true})
	o := "http://" + a.host
	if w := credCall(a, `{"Action":"add","URL":"https://example.com","User":"bob","Secret":"s3cretPASS"}`, o); w.Code != 200 {
		t.Fatal(w.Code)
	}
	// A readable file must never be reset.
	if w := credCall(a, `{"Action":"reset-file","Confirm":"reset-unreadable-file"}`, o); w.Code != 400 {
		t.Fatal("readable file reset", w.Code)
	}
	if err := os.WriteFile(a.credentials.path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := credCall(a, `{"Action":"list"}`, o)
	if l.Code != 200 || !strings.Contains(l.Body.String(), `"FileDamaged":true`) {
		t.Fatal(l.Code, l.Body.String())
	}
	if w := credCall(a, `{"Action":"add","URL":"https://example.com","User":"x","Secret":"abcd1234"}`, o); w.Code == 200 {
		t.Fatal("add must fail while the file is damaged")
	}
	if w := credCall(a, `{"Action":"reset-file"}`, o); w.Code != 400 {
		t.Fatal("needs confirmation", w.Code)
	}
	if w := credCall(a, `{"Action":"reset-file","Confirm":"reset-unreadable-file"}`, o); w.Code != 200 {
		t.Fatal("reset", w.Code)
	}
	ents, _ := os.ReadDir(dir)
	moved := false
	for _, e := range ents {
		if strings.Contains(e.Name(), ".damaged-") {
			moved = true
		}
	}
	if !moved {
		t.Fatal("damaged file must be kept aside, not deleted")
	}
	if w := credCall(a, `{"Action":"add","URL":"https://example.com","User":"bob","Secret":"s3cretPASS"}`, o); w.Code != 200 {
		t.Fatal("add after reset", w.Code)
	}
	// Oversize file counts as damaged too.
	if err := os.WriteFile(a.credentials.path, make([]byte, credentialFileLimit+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if !a.credentials.FileDamaged() {
		t.Fatal("oversize must be damaged")
	}
}

func TestDownloadFoldersRefusePrivateCredentialFolder(t *testing.T) {
	a := testApp(t)
	inside := filepath.Join(a.credentialDir(), "dl")
	for _, f := range []string{a.credentialDir(), inside} {
		if !a.folderInsideCredentials(f) {
			t.Fatal("must be refused:", f)
		}
		if a.applySettings(f, 0, 0, nil, nil) == nil {
			t.Fatal("settings accepted", f)
		}
		if a.saveTemporaryFolder(f) == nil {
			t.Fatal("temp folder accepted", f)
		}
	}
	for _, f := range []string{a.dir, filepath.Join(a.dir, "credentials-other"), filepath.Join(a.dir, "downloads"), t.TempDir()} {
		if a.folderInsideCredentials(f) {
			t.Fatal("must be allowed:", f)
		}
	}
	if _, e := a.admitBatch([]BatchAdmissionEntry{{URL: "https://example.com/a.bin", Name: "a.bin"}}, "main", inside, "r1"); e == nil {
		t.Fatal("admission into the private folder accepted")
	}
}

func TestResetDamagedFileNeverOverwritesEarlierBackup(t *testing.T) {
	dir := t.TempDir()
	s := newCredentialStore(dir, fakeProtector{real: true})
	var names []string
	for i := 0; i < 3; i++ {
		if err := os.WriteFile(s.path, []byte("{bad"+strings.Repeat("x", i)), 0o600); err != nil {
			t.Fatal(err)
		}
		n, e := s.ResetDamagedFile()
		if e != nil {
			t.Fatal(e)
		}
		names = append(names, n)
	}
	seen := map[string]bool{}
	for i, n := range names {
		if seen[n] {
			t.Fatal("backup name reused", n)
		}
		seen[n] = true
		b, e := os.ReadFile(filepath.Join(dir, n))
		if e != nil || string(b) != "{bad"+strings.Repeat("x", i) {
			t.Fatal("backup content lost or overwritten", n, string(b))
		}
	}
}

func TestResetRefusesNonRegularStorePath(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	a.credentials = newCredentialStore(dir, fakeProtector{real: true})
	if err := os.Mkdir(a.credentials.path, 0o700); err != nil {
		t.Fatal(err)
	}
	o := "http://" + a.host
	l := credCall(a, `{"Action":"list"}`, o)
	if !strings.Contains(l.Body.String(), `"FileDamaged":true`) || !strings.Contains(l.Body.String(), `"ManualRecovery":true`) {
		t.Fatal(l.Body.String())
	}
	if w := credCall(a, `{"Action":"reset-file","Confirm":"reset-unreadable-file"}`, o); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if st, e := os.Stat(a.credentials.path); e != nil || !st.IsDir() {
		t.Fatal("original must stay")
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatal("no placeholder may be left", len(ents))
	}
}
