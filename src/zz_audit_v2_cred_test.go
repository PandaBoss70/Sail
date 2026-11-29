// Edited by the implementer: s.Use no longer exists (the store only hands out a redirect-refusing client, see
// credUse in credential_core_test.go). Each test keeps its original assertion against the new API.
package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func credStore(t *testing.T) *credentialStore {
	return newCredentialStore(t.TempDir(), fakeProtector{real: true})
}

// 1: sealed blob is not bound to origin or user name. Editing the file retargets the secret.
func TestAuditCredSealNotBoundToOrigin(t *testing.T) {
	s := credStore(t)
	sec := throwaway()
	v, _ := s.Add("https://bank.example/", "alice", []byte(sec))
	b, _ := os.ReadFile(s.path)
	var recs []credentialRecord
	json.Unmarshal(b, &recs)
	recs[0].Origin = "https://evil.example"
	nb, _ := json.Marshal(recs)
	os.WriteFile(s.path, nb, 0o600)
	r, _ := http.NewRequest("GET", "https://evil.example/", nil)
	if _, h, e := credUse(s, v.ID, r); e == nil && h != "" {
		t.Error("DEFECT: edited Origin in credentials.json makes the saved password go to another origin", sec)
	}
}

// 2: the Authorization header set by Use is forwarded by Go's default redirect policy to the same host on
// another port and over http. Only credentialRedirectAllowed prevents it and nothing enforces it.
func TestAuditCredHeaderSurvivesDefaultRedirect(t *testing.T) {
	var got string
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Get("Authorization") }))
	defer plain.Close()
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, plain.URL+"/x", 302) }))
	defer tls.Close()
	s := credStore(t)
	v, _ := s.Add(tls.URL, "bob", []byte(throwaway()))
	req, _ := http.NewRequest("GET", tls.URL+"/", nil)
	c, _, e := s.Client(v.ID, tls.Client())
	if e != nil {
		t.Fatal(e)
	}
	c.Do(req)
	if got != "" {
		t.Errorf("HAZARD: default client forwarded Authorization to http on another port of the same host (credentialRedirectAllowed is advisory only): %q", got[:10])
	}
}

// 3: Use does not look at req.Host.
func TestAuditCredHostHeaderOverride(t *testing.T) {
	s := credStore(t)
	v, _ := s.Add("https://files.example.com/", "bob", []byte(throwaway()))
	r, _ := http.NewRequest("GET", "https://files.example.com/", nil)
	r.Host = "evil.test"
	if _, h, e := credUse(s, v.ID, r); e == nil && h != "" {
		t.Error("DEFECT (low): credential applied to a request whose Host header names another site")
	}
}

// 4: stale <file>.tmp left by a crash blocks every later save.
func TestAuditCredStaleTmpBlocksSaves(t *testing.T) {
	s := credStore(t)
	os.WriteFile(s.path+".tmp", []byte("x"), 0o600)
	if _, e := s.Add("https://a.example/", "u", []byte("p")); e != nil {
		t.Errorf("DEFECT: Add fails permanently after a stale credentials.json.tmp (O_EXCL, no cleanup): %v", e)
	}
}

// 5: non-UTF-8 user name is stored changed (json replacement char), so the saved name differs from the typed one.
func TestAuditCredInvalidUTF8UserName(t *testing.T) {
	s := credStore(t)
	if v, e := s.Add("https://a.example/", "a\xffb", []byte("p")); e == nil {
		if v.Username != "a\xffb" {
			t.Logf("view returns %q", v.Username)
		}
		l, _ := s.List()
		if l[0].Username != "a\xffb" {
			t.Errorf("DEFECT (low): user name altered on save: %q", l[0].Username)
		}
	}
}

// 6: redactor covers the raw secret and base64(user:secret) only.
func TestAuditCredRedactorGaps(t *testing.T) {
	s := credStore(t)
	sec := "p@ss w/rd&1"
	v, _ := s.Add("https://a.example/", "bob", []byte(sec))
	r, _ := http.NewRequest("GET", "https://a.example/", nil)
	red, _, _ := credUse(s, v.ID, r)
	jb, _ := json.Marshal(sec)
	forms := map[string]string{
		"urlquery": url.QueryEscape(sec), "urlpath": url.PathEscape(sec), "json": string(jb),
		"b64-secret-only": base64.StdEncoding.EncodeToString([]byte(sec)),
		"b64-url":         base64.URLEncoding.EncodeToString([]byte("bob:" + sec)),
		"b64-nopad":       base64.RawStdEncoding.EncodeToString([]byte("bob:" + sec)),
	}
	for n, f := range forms {
		if f != sec && strings.Contains(red("err "+f), f) {
			t.Logf("redactor leaves %s form: %s", n, f)
			t.Fail()
		}
	}
	// very short secret: replacement hits unrelated text but the header is redacted
	v2, _ := s.Add("https://b.example/", "bob", []byte("a"))
	r2, _ := http.NewRequest("GET", "https://b.example/", nil)
	red2, _, _ := credUse(s, v2.ID, r2)
	if out := red2("data banana"); strings.Contains(out, "dat") && !strings.Contains(out, "[hidden]") {
		t.Log("short secret not replaced")
	} else {
		t.Logf("NOTE: 1-char secret rewrites unrelated text: %q", out)
	}
}

// 7: origin parser edges.
func TestAuditCredOriginEdges(t *testing.T) {
	for _, in := range []string{"https://example.com./", "https://ex%61mple.com/", "https://[::1]:8443/", "https://[::1]/", "https://EXAMPLE.com:0443/", "https://b\u00fccher.de/", "https://xn--bcher-kva.de/", "https://example.com:/", "HTTPS://Example.com"} {
		o, e := credentialOrigin(in)
		t.Logf("%-28s -> %q %v", in, o, e)
	}
	a, _ := credentialOrigin("https://b\u00fccher.de/")
	b, _ := credentialOrigin("https://xn--bcher-kva.de/")
	if a != b {
		t.Log("NOTE: IDN and punycode forms are different origins (fails closed, false reject)")
	}
	if o, _ := credentialOrigin("https://[::1]:8443/"); strings.Contains(o, "[") == false {
		t.Logf("NOTE: IPv6 origin string lacks brackets: %q", o)
	}
}

// 8: Use with a request lacking URL panics instead of refusing.
func TestAuditCredUseNilURL(t *testing.T) {
	s := credStore(t)
	v, _ := s.Add("https://a.example/", "u", []byte("p"))
	defer func() {
		if recover() != nil {
			t.Error("DEFECT (low): Use panics on a request with nil URL")
		}
	}()
	_ = v
	credUse(s, v.ID, &http.Request{Header: http.Header{}})
}

// 9: tampered record with non-normalized or invalid fields is used as is (load does no validation).
func TestAuditCredLoadDoesNotValidate(t *testing.T) {
	s := credStore(t)
	v, _ := s.Add("https://a.example/", "u", []byte("p"))
	b, _ := os.ReadFile(s.path)
	var recs []credentialRecord
	json.Unmarshal(b, &recs)
	recs[0].Username = "x:y\r\nInjected: 1"
	recs[0].Kind = "bearer"
	nb, _ := json.Marshal(recs)
	os.WriteFile(s.path, nb, 0o600)
	r, _ := http.NewRequest("GET", "https://a.example/", nil)
	if _, h, e := credUse(s, v.ID, r); e == nil {
		t.Errorf("DEFECT (low): a record whose Kind/Username fail the Add rules was used: %q", h)
	}
}
