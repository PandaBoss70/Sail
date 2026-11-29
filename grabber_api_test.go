package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGrabberAPIPrepareZeroNetworkOriginsAndHandle(t *testing.T) {
	a := testApp(t)
	a.host = "127.0.0.1:18444"
	call := func(action, origin, token string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]interface{}{"Action": action, "URL": "https://example.test/docs/index.html", "Depth": 0, "Pages": 2, "Candidates": 10, "Token": token})
		r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/grabber", bytes.NewReader(raw))
		r.Header.Set("X-Sail", "1")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w
	}
	for _, o := range []string{"", "chrome-extension://abc", "https://other.test"} {
		if w := call("prepare", o, ""); w.Code != 403 {
			t.Fatal(o, w.Code)
		}
	}
	w := call("prepare", "http://"+a.host, "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var data struct {
		Token string
		Scope sailGrabberScope
	}
	json.Unmarshal(w.Body.Bytes(), &data)
	if data.Token == "" || data.Scope.Directory != "/docs/" {
		t.Fatal(data)
	}
	if w = call("status", "http://"+a.host, "wrong"); w.Code != 400 {
		t.Fatal("results disclosed")
	}
	if w = call("clear", "http://"+a.host, data.Token); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if a.grabber.authorized(data.Token, time.Now()) {
		t.Fatal("clear retained handle")
	}
}

func TestGrabberFilenameSelectionPrivateSnapshotNoNetworkOrQueue(t *testing.T) {
	a := testApp(t)
	a.host = "127.0.0.1:18444"
	scope, _ := newGrabberScope("https://example.test/docs/", 0, 5, 10)
	token, _ := a.grabber.prepare(scope, time.Now())
	defer a.grabber.clear()
	a.grabber.mu.Lock()
	a.grabber.result = sailGrabberResult{Status: "finished-limited-scan", Links: []sailGrabberLink{{URL: scope.Start + "ONE.ZIP", Kind: "unclassified-link"}, {URL: scope.Start + "skip.zip", Kind: "asset"}, {URL: scope.Start + "photo.png", Kind: "asset"}, {URL: scope.Start + "sub/", Kind: "unclassified-link"}}}
	expires := a.grabber.expires
	a.grabber.mu.Unlock()
	call := func(tok, include, exclude string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]interface{}{"Action": "select-filenames", "Token": tok, "Include": include, "Exclude": exclude})
		r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/grabber", bytes.NewReader(raw))
		r.Header.Set("X-Sail", "1")
		r.Header.Set("Origin", "http://"+a.host)
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w
	}
	if w := call("wrong", "*", ""); w.Code != 400 {
		t.Fatal("private result exposed")
	}
	w := call(token, "*.zip", "skip*")
	var out struct {
		URLs    []string
		Expires time.Time
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != 200 || len(out.URLs) != 1 || out.URLs[0] != scope.Start+"ONE.ZIP" || !out.Expires.Equal(expires) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call(token, "*.zip?", ""); w.Code != 400 {
		t.Fatal("invalid filter accepted")
	}
	a.grabber.mu.Lock()
	a.grabber.running = true
	a.grabber.mu.Unlock()
	if w := call(token, "*", ""); w.Code != 400 {
		t.Fatal("running selection accepted")
	}
	a.grabber.mu.Lock()
	a.grabber.running = false
	a.grabber.mu.Unlock()
	result, _, _, _ := a.grabber.authorizedSnapshot(token, time.Now())
	if len(result.Links) != 4 {
		t.Fatal("filter changed findings")
	}
}
