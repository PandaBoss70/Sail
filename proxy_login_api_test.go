package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func proxyCall(a *App, body, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/proxy-logins", strings.NewReader(body))
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	a.proxyLoginAPI(w, r)
	return w
}

func TestProxyLoginAPIGateOff(t *testing.T) {
	a := testApp(t)
	a.proxyLogins = newProxyLoginStore(t.TempDir(), fakeProtector{real: true})
	o := "http://" + a.host
	for _, b := range []string{`{"Action":"list"}`, `{"Action":"add","URL":"http://127.0.0.1:8080","User":"u","Secret":"throwaway1"}`, `{"Action":"delete","ID":"x"}`} {
		if w := proxyCall(a, b, o); w.Code != 403 || strings.Contains(w.Body.String(), "throwaway1") {
			t.Fatal("gate off must refuse", b, w.Code)
		}
	}
	files, _ := filepath.Glob(filepath.Join(a.credentialDir(), "*"))
	if len(files) != 0 {
		t.Fatal("gate off must write nothing", files)
	}
}

func TestProxyLoginAPI(t *testing.T) {
	proxyLoginOn(t)
	a := testApp(t)
	o := "http://" + a.host
	// Real protector is unavailable off Windows.
	if w := proxyCall(a, `{"Action":"list"}`, o); w.Code != 501 {
		t.Fatal("expected unavailable", w.Code)
	}
	dir := t.TempDir()
	a.proxyLogins = newProxyLoginStore(dir, fakeProtector{real: true})
	if w := proxyCall(a, `{"Action":"list"}`, "http://evil"); w.Code != 403 {
		t.Fatal("origin", w.Code)
	}
	if w := proxyCall(a, `{"Action":"list"}`, ""); w.Code != 403 {
		t.Fatal("no origin", w.Code)
	}
	w := proxyCall(a, `{"Action":"add","URL":"http://127.0.0.1:8080","User":"bob","Secret":"throwawayPW1"}`, o)
	if w.Code != 200 || strings.Contains(w.Body.String(), "throwawayPW1") {
		t.Fatal(w.Code, w.Body.String())
	}
	// A remote plain proxy is refused unless the confirm box value is sent, and refusal text has no secret.
	w = proxyCall(a, `{"Action":"add","URL":"http://proxy.example.com:8080","User":"bob","Secret":"throwawayPW2"}`, o)
	if w.Code != 400 || strings.Contains(w.Body.String(), "throwawayPW2") || strings.Contains(w.Body.String(), "proxy.example.com") {
		t.Fatal("remote must be refused", w.Code, w.Body.String())
	}
	if w = proxyCall(a, `{"Action":"add","URL":"http://proxy.example.com:8080","User":"bob","Secret":"throwawayPW2","AllowRemote":true}`, o); w.Code != 200 || strings.Contains(w.Body.String(), "throwawayPW2") {
		t.Fatal("confirmed remote", w.Code)
	}
	if w = proxyCall(a, `{"Action":"add","URL":"http://127.0.0.1:8081","User":"bob","Secret":""}`, o); w.Code != 400 {
		t.Fatal("empty password", w.Code)
	}
	l := proxyCall(a, `{"Action":"list"}`, o)
	if l.Code != 200 || strings.Contains(l.Body.String(), "throwawayPW") || strings.Contains(strings.ToLower(l.Body.String()), "secret") || !strings.Contains(l.Body.String(), "bob") {
		t.Fatal(l.Body.String())
	}
	if w = proxyCall(a, `{"Action":"list","Extra":1}`, o); w.Code != 400 {
		t.Fatal("unknown field", w.Code)
	}
	if w = proxyCall(a, `{"Action":"delete","ID":"nope"}`, o); w.Code != 400 {
		t.Fatal("delete unknown", w.Code)
	}
	// Nothing on disk holds the passwords in clear.
	_ = filepath.Walk(dir, func(p string, i os.FileInfo, e error) error {
		if e == nil && !i.IsDir() {
			b, _ := os.ReadFile(p)
			if strings.Contains(string(b), "throwawayPW") {
				t.Fatal("clear password on disk", p)
			}
		}
		return nil
	})
}

func TestProxyLoginAPIRoute(t *testing.T) {
	a := testApp(t)
	o := "http://" + a.host
	if c := postRoute(t, a, "proxy-logins", o, map[string]interface{}{"Action": "list"}); c != 403 {
		t.Fatal("routed, gate off must refuse", c)
	}
	proxyLoginOn(t)
	if c := postRoute(t, a, "proxy-logins", o, map[string]interface{}{"Action": "list"}); c != 501 {
		t.Fatal("routed with the real protector off Windows", c)
	}
	if c := postRoute(t, a, "proxy-logins", "chrome-extension://abc", map[string]interface{}{"Action": "list"}); c != 403 {
		t.Fatal("extension origin must be refused", c)
	}
}

func TestProxyLoginAPIDeleteWhileReferenced(t *testing.T) {
	proxyLoginOn(t)
	a := testApp(t)
	o := "http://" + a.host
	a.proxyLogins = newProxyLoginStore(t.TempDir(), fakeProtector{real: true})
	w := proxyCall(a, `{"Action":"add","URL":"http://127.0.0.1:8080","User":"bob","Secret":"throwawayPW1"}`, o)
	var v proxyLoginView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.ID == "" {
		t.Fatal(w.Code, w.Body.String())
	}
	a.mu.Lock()
	a.state.DownloadProxy = DownloadProxy{Mode: "manual", URL: "http://127.0.0.1:8080", CredentialID: v.ID}
	a.mu.Unlock()
	w = proxyCall(a, `{"Action":"delete","ID":"`+v.ID+`"}`, o)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "Choose No login") || strings.Contains(w.Body.String(), "A download that can") {
		t.Fatal("in-use delete must be refused", w.Code, w.Body.String())
	}
	if l := proxyCall(a, `{"Action":"list"}`, o); !strings.Contains(l.Body.String(), v.ID) {
		t.Fatal("login must still exist after a refused delete")
	}
	if _, _, e := a.proxyLogins.Resolve(v.ID, "http://127.0.0.1:8080"); e != nil {
		t.Fatal("the saved proxy must still resolve its login", e)
	}
	// The HTTPS slot counts too.
	a.mu.Lock()
	a.state.DownloadProxy = DownloadProxy{Mode: "manual", URL: "http://127.0.0.1:9", HTTPSURL: "http://127.0.0.1:8080", HTTPSCredentialID: v.ID}
	a.mu.Unlock()
	if w = proxyCall(a, `{"Action":"delete","ID":"`+v.ID+`"}`, o); w.Code != 409 {
		t.Fatal("HTTPS slot in-use delete must be refused", w.Code)
	}
	// Unreferenced: deleted.
	a.mu.Lock()
	a.state.DownloadProxy = DownloadProxy{Mode: "direct"}
	a.mu.Unlock()
	if w = proxyCall(a, `{"Action":"delete","ID":"`+v.ID+`"}`, o); w.Code != 200 {
		t.Fatal("unreferenced delete", w.Code, w.Body.String())
	}
	if _, _, e := a.proxyLogins.Resolve(v.ID, "http://127.0.0.1:8080"); e == nil {
		t.Fatal("deleted login must not resolve")
	}
}

func TestProxyLoginInUseByJobAndSelectionVisibility(t *testing.T) {
	proxyLoginOn(t)
	a := testApp(t)
	o := "http://" + a.host
	a.proxyLogins = newProxyLoginStore(t.TempDir(), fakeProtector{real: true})
	var v proxyLoginView
	w := proxyCall(a, `{"Action":"add","URL":"http://127.0.0.1:8080","User":"bob","Secret":"throwawayPW1"}`, o)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatal(w.Code)
	}
	px := DownloadProxy{Mode: "manual", URL: "http://127.0.0.1:8080", CredentialID: v.ID}
	a.mu.Lock()
	a.state.Jobs = append(a.state.Jobs, &Job{ID: "j1", Status: "paused", Proxy: px}, &Job{ID: "j2", Status: "complete", Proxy: px})
	a.mu.Unlock()
	if w = proxyCall(a, `{"Action":"delete","ID":"`+v.ID+`"}`, o); w.Code != 409 {
		t.Fatal("a job that can still run keeps its login", w.Code)
	} else if !strings.Contains(w.Body.String(), "A download that can still run") || strings.Contains(w.Body.String(), "Choose No login") {
		t.Fatal("the job case needs its own message", w.Body.String())
	}
	a.mu.Lock()
	a.state.Jobs[0].Status = "canceled"
	a.mu.Unlock()
	if w = proxyCall(a, `{"Action":"delete","ID":"`+v.ID+`"}`, o); w.Code != 200 {
		t.Fatal("finished and canceled jobs must not block", w.Code)
	}
	// The saved ids reach the local page only.
	a.mu.Lock()
	a.state.DownloadProxy = px
	a.mu.Unlock()
	get := func(origin string) string {
		r := httptest.NewRequest("GET", "http://"+a.host+"/"+a.token+"/state", nil)
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w.Body.String()
	}
	if b := get(o); !strings.Contains(b, v.ID) {
		t.Fatal("local page must see the saved login id", b)
	}
	if b := get("chrome-extension://abc"); strings.Contains(b, v.ID) {
		t.Fatal("extension must not see the saved login id")
	}
}

// Static checks on the page: the proxy-login box starts hidden, the password field is masked and is cleared
// after every save attempt, and credential ids are only sent when the server says the feature is available.
// This does not run the page; the real-page pixel check does.
func TestProxyLoginPageStaticShape(t *testing.T) {
	h, _ := os.ReadFile("ui.html")
	j, _ := os.ReadFile("download_proxy_ui.js")
	if !strings.Contains(string(h), `id="proxyLoginBox" hidden`) || !strings.Contains(string(h), `id="proxyLoginPass" type="password"`) {
		t.Fatal("box must start hidden and the password field must be masked")
	}
	if !strings.Contains(string(j), `finally{el('proxyLoginPass').value=''}`) {
		t.Fatal("password must be cleared after a save attempt")
	}
	if !strings.Contains(string(j), "p.Mode==='manual'&&state&&state.proxyLoginSel") || !strings.Contains(string(j), "toast(st('Proxy login deleted.'))") {
		t.Fatal("Default must not re-seed logins and a delete needs a success toast")
	}
	if !strings.Contains(string(j), "state.proxyLoginSel") {
		t.Fatal("pickers must follow the saved selection")
	}
	if !strings.Contains(string(j), `proxyLoginShown()?{CredentialID`) {
		t.Fatal("credential ids must be sent only when available")
	}
	if strings.Contains(string(h), "No proxy passwords") {
		t.Fatal("stale claim about proxy passwords")
	}
	if !strings.Contains(string(j), "proxyLoginWant.a=el('proxyLoginSel').value") {
		t.Fatal("an unsaved pick must survive a list refresh")
	}
	if strings.Contains(string(j), "localStorage") || strings.Contains(string(j), "sessionStorage") {
		t.Fatal("no browser storage for proxy logins")
	}
}
