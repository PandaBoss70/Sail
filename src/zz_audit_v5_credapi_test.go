package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func v5call(a *App, path, host, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Host = host
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	a.handler(w, r)
	return w
}

func v5app(t *testing.T) (*App, string, map[string]string) {
	a := testApp(t)
	a.credentials = newCredentialStore(t.TempDir(), fakeProtector{real: true})
	return a, "/abc/credentials", map[string]string{"X-Sail": "1", "Origin": "http://" + a.host}
}

func TestAuditV5CredAPIGatesThroughRealHandler(t *testing.T) {
	a, p, h := v5app(t)
	body := `{"Action":"list"}`
	if w := v5call(a, p, a.host, body, h); w.Code != 200 {
		t.Fatal("baseline", w.Code, w.Body.String())
	}
	cases := []struct {
		name, path, host string
		hdr              map[string]string
		want             int
	}{
		{"no token", "/credentials", a.host, h, 404},
		{"wrong token", "/zzz/credentials", a.host, h, 404},
		{"wrong host", p, "evil.example", h, 403},
		{"rebinding host with port", p, "127.0.0.1:1", h, 403},
		{"no X-Sail", p, a.host, map[string]string{"Origin": "http://" + a.host}, 403},
		{"X-Sail wrong value", p, a.host, map[string]string{"X-Sail": "0", "Origin": "http://" + a.host}, 403},
		{"no Origin", p, a.host, map[string]string{"X-Sail": "1"}, 403},
		{"foreign Origin", p, a.host, map[string]string{"X-Sail": "1", "Origin": "http://evil.example"}, 403},
		{"Origin with suffix", p, a.host, map[string]string{"X-Sail": "1", "Origin": "http://" + a.host + ".evil.example"}, 403},
		{"https Origin", p, a.host, map[string]string{"X-Sail": "1", "Origin": "https://" + a.host}, 403},
		{"null Origin", p, a.host, map[string]string{"X-Sail": "1", "Origin": "null"}, 403},
		{"chrome extension", p, a.host, map[string]string{"X-Sail": "1", "Origin": "chrome-extension://abcdef"}, 403},
		{"firefox extension", p, a.host, map[string]string{"X-Sail": "1", "Origin": "moz-extension://abcdef"}, 403},
	}
	for _, c := range cases {
		w := v5call(a, c.path, c.host, body, c.hdr)
		if w.Code != c.want {
			t.Errorf("%s: %d want %d", c.name, w.Code, c.want)
		}
		if c.name == "chrome extension" && w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Log("NOTE: handler still reflects CORS allow-origin for extension origins on this route (response is 403, body has no data)")
		}
	}
	// GET and other methods do not reach the API
	r := httptest.NewRequest("GET", p, nil)
	r.Host = a.host
	r.Header.Set("X-Sail", "1")
	w := httptest.NewRecorder()
	a.handler(w, r)
	if w.Code == 200 {
		t.Error("GET reached credentials route")
	}
	// extension preflight must not make the route usable
	r = httptest.NewRequest("OPTIONS", p, nil)
	r.Host = a.host
	r.Header.Set("Origin", "chrome-extension://abcdef")
	w = httptest.NewRecorder()
	a.handler(w, r)
	t.Logf("NOTE: OPTIONS preflight from an extension origin answers %d with Allow-Methods POST; the POST itself is refused", w.Code)
}

func TestAuditV5CredAPISecretNeverInResponsesOrErrors(t *testing.T) {
	a, p, h := v5app(t)
	sec := "TOPSECRET-" + throwaway()
	bodies := []string{
		`{"Action":"add","URL":"https://a.example","User":"u","Secret":"` + sec + `"}`,
		`{"Action":"add","URL":"https://a.example","User":"u","Secret":"` + sec + `"}`, // duplicate
		`{"Action":"add","URL":"http://a.example","User":"u","Secret":"` + sec + `"}`,
		`{"Action":"add","URL":"https://a.example","User":"u:x","Secret":"` + sec + `"}`,
		`{"Action":"add","URL":"https://a.example","User":"","Secret":"` + sec + `"}`,
		`{"Action":"add","URL":"https://a.example","User":"u","Secret":"` + sec + `","Extra":1}`,
		`{"Action":"add","URL":"https://a.example","User":"u","Secret":"` + sec + `"} {"x":1}`,
		`{"Action":"nope","Secret":"` + sec + `"}`,
		`{"Action":"add","URL":"https://a.example","User":"u","Secret":"` + sec + strings.Repeat("a", 20000) + `"}`,
		`{"Action":"add","URL":"https://b.example","User":"u","Secret":"` + sec + `\u0000"}`,
		`not json ` + sec,
	}
	for i, b := range bodies {
		w := v5call(a, p, a.host, b, h)
		if strings.Contains(w.Body.String(), sec) || strings.Contains(w.Header().Get("Content-Type")+w.Body.String(), "TOPSECRET") {
			t.Errorf("body %d echoed the secret: %q", i, w.Body.String())
		}
		for k, v := range w.Header() {
			if strings.Contains(strings.Join(v, ""), sec) {
				t.Errorf("header %s carries the secret", k)
			}
		}
	}
	w := v5call(a, p, a.host, `{"Action":"list"}`, h)
	if strings.Contains(w.Body.String(), sec) || strings.Contains(strings.ToLower(w.Body.String()), "sealed") {
		t.Errorf("list leaks: %s", w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Error("no-store missing")
	}
	b, _ := os.ReadFile(a.credentials.path)
	if strings.Contains(string(b), sec) {
		t.Error("secret on disk")
	}
	// other persisted app files must not hold it either
	filepath.Walk(a.dir, func(p string, fi os.FileInfo, e error) error {
		if e == nil && fi.Mode().IsRegular() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), sec) {
				t.Errorf("secret in %s", p)
			}
		}
		return nil
	})
}

func TestAuditV5CredAPIDefaultStoreOffWindows(t *testing.T) {
	a := testApp(t)
	a.credentials = nil
	h := map[string]string{"X-Sail": "1", "Origin": "http://" + a.host}
	w := v5call(a, "/abc/credentials", a.host, `{"Action":"add","URL":"https://a.example","User":"u","Secret":"pass1234"}`, h)
	if w.Code != 501 {
		t.Errorf("code %d", w.Code)
	}
	if _, e := os.Stat(filepath.Join(a.dir, "credentials")); e == nil {
		t.Error("credentials folder created while unavailable")
	}
}

func TestAuditV5CredAPIDestructiveSemantics(t *testing.T) {
	a, p, h := v5app(t)
	v5call(a, p, a.host, `{"Action":"add","URL":"https://a.example","User":"u","Secret":"pass1234"}`, h)
	l, _ := a.credentials.List()
	// remove-damaged keeps valid logins; delete removes exactly the id
	w := v5call(a, p, a.host, `{"Action":"remove-damaged"}`, h)
	l2, _ := a.credentials.List()
	if w.Code != 200 || len(l2) != 1 || l2[0].ID != l[0].ID {
		t.Fatal("remove-damaged touched a valid login", w.Body.String())
	}
	if w := v5call(a, p, a.host, `{"Action":"delete","ID":"`+l[0].ID[:5]+`"}`, h); w.Code == 200 {
		t.Error("prefix id deleted")
	}
	if w := v5call(a, p, a.host, `{"Action":"delete","ID":""}`, h); w.Code == 200 {
		t.Error("empty id deleted")
	}
	if l3, _ := a.credentials.List(); len(l3) != 1 {
		t.Fatal("login lost")
	}
	// when-done gate: credentials writes are accepted while Sail reports it is closing
	a.doneCommitted.Store(true)
	w = v5call(a, p, a.host, `{"Action":"add","URL":"https://c.example","User":"u","Secret":"pass1234"}`, h)
	if w.Code == http.StatusOK {
		t.Log("NOTE: add is accepted while doneCommitted (route sits before the closing gate, like grabber and sync); auto-exit is parked so this is inert today")
	}
	a.doneCommitted.Store(false)
	// damaged file: list reports Damaged count and removal reports Removed
	_ = os.WriteFile(a.credentials.path, []byte(`[{"id":"x","origin":"o","kind":"k","username":"u","sealed":"s"}]`), 0o600)
	w = v5call(a, p, a.host, `{"Action":"list"}`, h)
	if !strings.Contains(w.Body.String(), `"Damaged":1`) {
		t.Errorf("list: %s", w.Body.String())
	}
	w = v5call(a, p, a.host, `{"Action":"remove-damaged"}`, h)
	if !strings.Contains(w.Body.String(), `"Removed":1`) {
		t.Errorf("remove: %s", w.Body.String())
	}
	// unreadable (garbled) file: list is 500 and gives no reset path
	_ = os.WriteFile(a.credentials.path, []byte("{garbled"), 0o600)
	// EDITED in v48 (implementer): list now answers 200 with FileDamaged:true and a confirmed reset-file action exists.
	w = v5call(a, p, a.host, `{"Action":"list"}`, h)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"FileDamaged":true`) {
		t.Errorf("list on garbled file: %d %s", w.Code, w.Body.String())
	}
	w = v5call(a, p, a.host, `{"Action":"remove-damaged"}`, h)
	if w.Code != 500 {
		t.Errorf("remove-damaged on garbled file: %d", w.Code)
	}
	t.Log("LIMIT: a garbled/oversize credentials.json has no API reset (list and remove-damaged both 500); the UI needs a separate reset action")
}

func TestAuditV5CredAPIBodyBounds(t *testing.T) {
	a, p, h := v5app(t)
	big := `{"Action":"list","URL":"` + strings.Repeat("a", 11000) + `"}`
	if w := v5call(a, p, a.host, big, h); w.Code != 400 {
		t.Errorf("oversize body %d", w.Code)
	}
	if w := v5call(a, p, a.host, ``, h); w.Code != 400 {
		t.Errorf("empty body %d", w.Code)
	}
	if w := v5call(a, p, a.host, `{"action":"LIST"}`, h); w.Code == 200 {
		t.Log("NOTE: field names are case-insensitive (Go decoder), action value is exact")
	}
	if w := v5call(a, p, a.host, `{"Action":"list","Action":"delete","ID":"x"}`, h); w.Code != 400 {
		t.Logf("NOTE: duplicate JSON keys accepted, last wins (%d); not exploitable by a cross-origin page because X-Sail and Origin gates come first", w.Code)
	}
}
