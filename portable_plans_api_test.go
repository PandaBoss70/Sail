package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestPortablePlansAPIGatesAndExactCommit(t *testing.T) {
	a := testApp(t)
	a.host = "127.0.0.1:18444"
	a.token = "testtoken"
	folder := t.TempDir()
	data := string(planFixture(t))
	call := func(q interface{}, origin string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(q)
		r := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/portable-plans", bytes.NewReader(raw))
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Sail", "1")
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w
	}
	for _, action := range []string{"import-review", "import", "export-review", "export", "cancel"} {
		for _, o := range []string{"", "https://evil.test", "chrome-extension://abc"} {
			if w := call(map[string]interface{}{"Action": action}, o); w.Code != 403 {
				t.Fatal("origin", action, o, w.Code)
			}
		}
	}
	q := map[string]interface{}{"Action": "import-review", "Data": data, "QueueID": "main", "Folder": folder}
	w := call(q, "http://"+a.host)
	if w.Code != 200 || len(a.state.Jobs) != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	var r struct{ Token string }
	json.Unmarshal(w.Body.Bytes(), &r)
	q["Action"] = "import"
	q["Token"] = r.Token
	w = call(q, "http://"+a.host)
	if w.Code != 200 || len(a.state.Jobs) != 2 {
		t.Fatal(w.Code, w.Body.String())
	}
	if call(q, "http://"+a.host).Code != 400 {
		t.Fatal("replay")
	}
}
func TestPortablePlansReceiptReconcileAfterRemovalRestart(t *testing.T) {
	a := testApp(t)
	a.host = "127.0.0.1:18444"
	folder := t.TempDir()
	raw := planFixture(t)
	_, tok, e := a.reviewPortablePlanImport(raw, "main", folder)
	if e != nil {
		t.Fatal(e)
	}
	rid := a.portablePlanReview.RequestID
	ids, e := a.applyPortablePlanImport(raw, "main", folder, tok)
	if e != nil {
		t.Fatal(e)
	}
	a.state.Jobs = a.state.Jobs[1:]
	a.save()
	b, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	b.host = a.host
	body, _ := json.Marshal(map[string]string{"Action": "import-status", "RequestID": rid})
	r := httptest.NewRequest("POST", "http://"+b.host+"/portable-plans", bytes.NewReader(body))
	r.Header.Set("Origin", "http://"+b.host)
	w := httptest.NewRecorder()
	b.portablePlansAPI(w, r)
	var result struct {
		Found            bool
		IDs              []string
		Present, Removed int
	}
	json.Unmarshal(w.Body.Bytes(), &result)
	if w.Code != 200 || !result.Found || result.Present != 1 || result.Removed != 1 || len(result.IDs) != 2 || result.IDs[0] != ids[0] || len(b.state.Jobs) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
}
