package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func credTestApp(t *testing.T) *App {
	a := testApp(t)
	a.credentials = newCredentialStore(t.TempDir(), fakeProtector{real: true})
	return a
}

func TestCredentialedDownloadClientOriginRules(t *testing.T) {
	a := credTestApp(t)
	var mu sync.Mutex
	var otherAuth []string
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		otherAuth = append(otherAuth, r.Header.Get("Authorization"))
		mu.Unlock()
	}))
	defer other.Close()
	var sameAuth []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sameAuth = append(sameAuth, r.Header.Get("Authorization"))
		mu.Unlock()
		switch r.URL.Path {
		case "/same":
			http.Redirect(w, r, "/file", 302)
		case "/away":
			http.Redirect(w, r, other.URL+"/x", 302)
		default:
			w.Write([]byte("body"))
		}
	}))
	defer srv.Close()
	v, e := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	if e != nil {
		t.Fatal(e)
	}
	cl := a.credentialedDownloadClient(srv.Client(), v.ID)
	res, e := cl.Get(srv.URL + "/same")
	if e != nil || res.StatusCode != 200 {
		t.Fatal("same-origin redirect should work", e)
	}
	res.Body.Close()
	mu.Lock()
	if len(sameAuth) != 2 || sameAuth[0] == "" || sameAuth[1] == "" {
		t.Fatal("login must be sent on both same-origin hops", sameAuth)
	}
	mu.Unlock()
	_, e = cl.Get(srv.URL + "/away")
	if e == nil || strings.Contains(e.Error(), "s3cretPASS") {
		t.Fatal("cross-origin redirect must fail without leaking", e)
	}
	mu.Lock()
	if len(otherAuth) != 0 {
		t.Fatal("other origin was contacted", otherAuth)
	}
	mu.Unlock()
	if e := a.credentialStore().Delete(v.ID); e != nil {
		t.Fatal(e)
	}
	if _, e := cl.Get(srv.URL + "/file"); e == nil {
		t.Fatal("deleted login must stop the download")
	}
	// A login that cannot be loaded must fail, never go out unauthenticated.
	cl2 := a.credentialedDownloadClient(srv.Client(), "missing")
	mu.Lock()
	n := len(sameAuth)
	mu.Unlock()
	if _, e := cl2.Get(srv.URL + "/file"); e == nil {
		t.Fatal("missing login must fail")
	}
	mu.Lock()
	if len(sameAuth) != n {
		t.Fatal("request went out without the login")
	}
	mu.Unlock()
}

func TestCheckDownloadCredential(t *testing.T) {
	a := credTestApp(t)
	good, _ := a.credentialStore().Add("https://files.example", "bob", []byte("longenough"))
	short, _ := a.credentialStore().Add("https://short.example", "bob", []byte("abc"))
	if e := a.checkDownloadCredentialLocked(t, "https://files.example/a.zip", good.ID, ""); e != nil {
		t.Fatal(e)
	}
	if a.checkDownloadCredentialLocked(t, "https://files.example/a.zip", good.ID, "req1") == nil {
		t.Fatal("browser handoff must not carry a login")
	}
	if a.checkDownloadCredentialLocked(t, "http://files.example/a.zip", good.ID, "") == nil {
		t.Fatal("http must be refused")
	}
	if a.checkDownloadCredentialLocked(t, "https://other.example/a.zip", good.ID, "") == nil {
		t.Fatal("origin mismatch must be refused")
	}
	if a.checkDownloadCredentialLocked(t, "https://files.example:8443/a.zip", good.ID, "") == nil {
		t.Fatal("port mismatch must be refused")
	}
	if a.checkDownloadCredentialLocked(t, "https://files.example/a.zip", "nope", "") == nil {
		t.Fatal("unknown login must be refused")
	}
	if a.checkDownloadCredentialLocked(t, "https://short.example/a.zip", short.ID, "") == nil {
		t.Fatal("short password must be refused")
	}
	b := testApp(t)
	b.credentials = newCredentialStore(t.TempDir(), fakeProtector{real: false})
	if b.checkDownloadCredentialLocked(t, "https://files.example/a.zip", "x", "") == nil {
		t.Fatal("unavailable store must be refused")
	}
}

func TestDynamicRefusesCredentialedJob(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: "j1", URL: "https://files.example/a.zip", Name: "a.zip", Status: "queued", CredentialID: "x"}
	a.mu.Lock()
	e := a.prepareDynamicJob(j)
	a.mu.Unlock()
	if e == nil || !strings.Contains(e.Error(), "saved login") {
		t.Fatal(e)
	}
}

// The API handlers hold a.mu when they call the check; calling it must not take the lock again.
func (a *App) checkDownloadCredentialLocked(t *testing.T, raw, id, req string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.checkDownloadCredential(raw, id, req)
}

func TestPrepareRouteBindsSavedLogin(t *testing.T) {
	a := credTestApp(t)
	v, _ := a.credentialStore().Add("https://files.example", "bob", []byte("longenough"))
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://files.example/a.zip", "Credential": v.ID})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var n int
	for _, j := range a.state.Jobs {
		if j.CredentialID == v.ID && j.URL == "https://files.example/a.zip" {
			n++
		}
	}
	if n != 1 {
		t.Fatal("job should carry the login id", n)
	}
	for _, bad := range []map[string]interface{}{
		{"URL": "https://other.example/a.zip", "Credential": v.ID},
		{"URL": "https://files.example/b.zip", "Credential": v.ID, "RequestID": "browser-1-1"},
		{"URL": "http://files.example/c.zip", "Credential": v.ID},
	} {
		if w := repairRequest(t, a, "prepare", bad); w.Code == 200 {
			t.Fatal("must refuse", bad)
		}
	}
	if strings.Contains(w.Body.String(), "longenough") {
		t.Fatal("response leaked")
	}
	for _, j := range a.state.Jobs {
		if strings.Contains(j.URL, "other.example") || strings.Contains(j.URL, "b.zip") || strings.Contains(j.URL, "c.zip") {
			t.Fatal("refused request created a job")
		}
	}
}
