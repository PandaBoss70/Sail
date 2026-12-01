package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestLanguagePersistenceAndIsolation(t *testing.T) {
	a, e := newApp(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	a.token = "language-test"
	a.host = "127.0.0.1:1234"
	folder := a.state.Folder
	key := append([]byte{}, a.private...)
	for _, code := range []string{"ar", "en", "zh-CN", "es", "fr", "pt", "hi", "ru", "la", "de", "es-419"} {
		body, _ := json.Marshal(map[string]string{"Language": code})
		r := httptest.NewRequest("POST", "http://127.0.0.1:1234/"+a.token+"/language", bytes.NewReader(body))
		r.Header.Set("X-Sail", "1")
		w := httptest.NewRecorder()
		a.handler(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", code, w.Code, w.Body.String())
		}
		if a.state.Language != code {
			t.Fatal("not applied")
		}
		if savedLanguage(a.dir) != code {
			t.Fatal("not persisted")
		}
		if a.state.Folder != folder || !bytes.Equal(key, a.private) {
			t.Fatal("unrelated state changed")
		}
	}
	for _, code := range []string{"../en", "xx", "", "AR"} {
		body, _ := json.Marshal(map[string]string{"Language": code})
		r := httptest.NewRequest("POST", "http://127.0.0.1:1234/"+a.token+"/language", bytes.NewReader(body))
		r.Header.Set("X-Sail", "1")
		w := httptest.NewRecorder()
		a.handler(w, r)
		if w.Code == 200 {
			t.Fatal("invalid language accepted", code)
		}
	}
	a2, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	if a2.state.Language != "es-419" {
		t.Fatal("restart lost language")
	}
	b, _ := os.ReadFile(filepath.Join(a.dir, "state.json"))
	if !bytes.Contains(b, []byte("es-419")) {
		t.Fatal("state missing language")
	}
}
