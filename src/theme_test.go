package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestThemeValidationPersistenceTokenAndRollback(t *testing.T) {
	a := testApp(t)
	if a.state.Theme != "" {
		t.Fatal("legacy default changed")
	}
	token := a.settingsTokens()["theme"]
	for _, choice := range []string{"light", "system", "dark"} {
		w := repairRequest(t, a, "theme", map[string]interface{}{"Theme": choice, "ExpectedSettingsToken": a.settingsTokens()["theme"]})
		if w.Code != 200 || a.state.Theme != choice {
			t.Fatal(choice, w.Code, a.state.Theme)
		}
		b, e := newApp(a.dir)
		if e != nil || b.state.Theme != choice {
			t.Fatal(choice, e)
		}
	}
	w := repairRequest(t, a, "theme", map[string]interface{}{"Theme": "light", "ExpectedSettingsToken": token})
	if w.Code != 409 || a.state.Theme != "dark" {
		t.Fatal("stale accepted", w.Code)
	}
	for _, bad := range []string{"", "LIGHT", "unexpected", " light "} {
		w = repairRequest(t, a, "theme", map[string]interface{}{"Theme": bad})
		if w.Code == 200 || a.state.Theme != "dark" {
			t.Fatal("invalid leaked", bad, w.Code)
		}
	}
	if e := os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700); e != nil {
		t.Fatal(e)
	}
	old := a.settingsTokens()["theme"]
	w = repairRequest(t, a, "theme", map[string]interface{}{"Theme": "light"})
	if w.Code == 200 || a.state.Theme != "dark" || a.settingsTokens()["theme"] != old {
		t.Fatal("failed save leaked", w.Code)
	}
}

func TestThemeFirstPaintInjectionAllowlist(t *testing.T) {
	a := testApp(t)
	for _, choice := range []string{"", "dark", "light", "system", `"><script>bad</script>`} {
		a.state.Theme = choice
		req := httptest.NewRequest("GET", "http://"+a.host+"/"+a.token+"/", nil)
		w := httptest.NewRecorder()
		a.handler(w, req)
		expected := choice
		if expected != "light" && expected != "system" {
			expected = "dark"
		}
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, `<html data-theme="`+expected+`" dir="ltr"`) {
			t.Fatal("first paint marker missing", choice, w.Code)
		}
		if strings.Contains(body, "<script>bad</script>") {
			t.Fatal("untrusted theme injected")
		}
		script := strings.Index(body, "if(document.documentElement.dataset.theme===")
		css := strings.Index(body, `href="theme.css"`)
		if script < 0 || css < script {
			t.Fatal("system resolution must precede CSS")
		}
	}
}
