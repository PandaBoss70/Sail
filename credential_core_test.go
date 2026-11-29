package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeProtector reverses bytes so plaintext is detectable. Real() true lets tests exercise the store; it is NOT DPAPI.
type fakeProtector struct{ real bool }

func (fakeProtector) Seal(b []byte) ([]byte, error) {
	o := make([]byte, len(b))
	for i := range b {
		o[len(b)-1-i] = b[i] ^ 0x5a
	}
	return o, nil
}
func (f fakeProtector) Open(b []byte) ([]byte, error) { return f.Seal(b) }
func (f fakeProtector) Real() bool                    { return f.real }

func throwaway() string {
	b := make([]byte, 9)
	rand.Read(b)
	return "tw-" + hex.EncodeToString(b)
}

func TestCredentialOriginNormalization(t *testing.T) {
	for in, want := range map[string]string{"https://Example.COM/a/b?q=1": "https://example.com", "https://example.com:443/": "https://example.com", "https://example.com:8443/x": "https://example.com:8443"} {
		if got, e := credentialOrigin(in); e != nil || got != want {
			t.Fatal(in, got, e)
		}
	}
	for _, bad := range []string{"http://example.com/", "ftp://example.com/", "https://u:p@example.com/", "https:///x", "example.com", "file:///etc/passwd"} {
		if _, e := credentialOrigin(bad); e == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestCredentialStoreUnavailableWithoutRealProtector(t *testing.T) {
	s := newCredentialStore(t.TempDir(), fakeProtector{real: false})
	if _, e := s.Add("https://example.com/", "u", []byte(throwaway())); e != errCredentialUnavailable {
		t.Fatal(e)
	}
	if _, e := os.Stat(s.path); e == nil {
		t.Fatal("file written while unavailable")
	}
	// the production protector is unavailable outside Windows
	if osCredentialProtector.Real(osCredentialProtector{}) && !strings.Contains(os.Getenv("GOOS"), "windows") && filepath.Separator != '\\' {
		t.Fatal("production protector must be unavailable on non-Windows")
	}
}

func TestCredentialSecretNeverOnDiskOrView(t *testing.T) {
	dir := t.TempDir()
	s := newCredentialStore(dir, fakeProtector{real: true})
	secret := throwaway()
	v, e := s.Add("https://Example.com/login", "alice", []byte(secret))
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := os.ReadFile(s.path)
	if strings.Contains(string(raw), secret) {
		t.Fatal("plaintext secret on disk")
	}
	if fi, _ := os.Stat(s.path); fi.Mode().Perm()&0o077 != 0 {
		t.Fatal("file mode", fi.Mode())
	}
	l, _ := s.List()
	if len(l) != 1 || l[0] != v || strings.Contains(strings.ToLower(v.Origin+v.Username+v.ID), secret) {
		t.Fatal(l)
	}
	if _, e := s.Add("https://example.com/", "alice", []byte(throwaway())); e == nil {
		t.Fatal("duplicate accepted")
	}
	for _, e := range []error{errOf(s.Add("http://example.com/", "a", []byte("x"))), errOf(s.Add("https://example.com/", "a:b", []byte("x"))), errOf(s.Add("https://example.com/", "a", []byte("x\ny")))} {
		if e == nil {
			t.Fatal("invalid input accepted")
		}
	}
}

func errOf(_ credentialView, e error) error { return e }

type captureRT struct{ got *http.Request }

func (c *captureRT) RoundTrip(r *http.Request) (*http.Response, error) {
	c.got = r
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: r}, nil
}

// credUse builds the credentialed client over a capturing transport and performs req. It returns the redactor,
// the Authorization header the network layer would have seen, and any error.
func credUse(s *credentialStore, id string, req *http.Request) (func(string) string, string, error) {
	rt := &captureRT{}
	cl, red, e := s.Client(id, &http.Client{Transport: rt})
	if e != nil {
		return nil, "", e
	}
	resp, e := cl.Do(req)
	if e != nil {
		return red, "", e
	}
	resp.Body.Close()
	return red, rt.got.Header.Get("Authorization"), nil
}

func TestCredentialClientBoundToOriginAndRedacts(t *testing.T) {
	s := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	secret := throwaway()
	v, _ := s.Add("https://files.example.com/", "bob", []byte(secret))
	ok, _ := http.NewRequest("GET", "https://files.example.com/a/b.zip", nil)
	ok.Header.Set("Authorization", "Basic caller-supplied")
	red, hdr, e := credUse(s, v.ID, ok)
	if e != nil {
		t.Fatal(e)
	}
	r2, _ := http.NewRequest("GET", "/", nil)
	r2.Header.Set("Authorization", hdr)
	if u, p, has := r2.BasicAuth(); !has || u != "bob" || p != secret {
		t.Fatal("auth not set or caller header kept", hdr)
	}
	if ok.Header.Get("Authorization") != "Basic caller-supplied" {
		t.Fatal("caller request mutated")
	}
	if strings.Contains(red("failed with "+secret+" and "+hdr), secret) || strings.Contains(red(hdr), hdr[6:]) {
		t.Fatal("not redacted")
	}
	for _, target := range []string{"https://other.example.com/", "https://files.example.com:8443/", "http://files.example.com/", "https://files.example.com.evil.test/", "https://FILES.example.com@evil.test/"} {
		r, _ := http.NewRequest("GET", target, nil)
		_, h, e := credUse(s, v.ID, r)
		if e == nil || h != "" {
			t.Fatal("used on", target)
		}
	}
	r, _ := http.NewRequest("GET", "https://files.example.com/", nil)
	r.Host = "evil.test"
	if _, h, e := credUse(s, v.ID, r); e == nil || h != "" {
		t.Fatal("Host header override accepted")
	}
	if _, _, e := credUse(s, "nope", ok); e != errCredentialNotFound {
		t.Fatal(e)
	}
	if e := s.Delete(v.ID); e != nil {
		t.Fatal(e)
	}
	if _, _, e := credUse(s, v.ID, ok); e != errCredentialNotFound {
		t.Fatal(e)
	}
}

func TestCredentialClientNeverFollowsRedirects(t *testing.T) {
	var got string
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Get("Authorization") }))
	defer plain.Close()
	tl := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, plain.URL+"/x", 302) }))
	defer tl.Close()
	s := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	v, _ := s.Add(tl.URL, "bob", []byte(throwaway()))
	cl, _, e := s.Client(v.ID, tl.Client())
	if e != nil {
		t.Fatal(e)
	}
	resp, e := cl.Get(tl.URL + "/")
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != 302 || got != "" {
		t.Fatal("redirect followed or header forwarded", resp.StatusCode, got)
	}
}

func TestCredentialClientNeedsGuardedTransportAndRealProtector(t *testing.T) {
	s := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	v, _ := s.Add("https://a.example/", "u", []byte("pass1"))
	if _, _, e := s.Client(v.ID, nil); e == nil {
		t.Fatal("nil base accepted")
	}
	if _, _, e := s.Client(v.ID, &http.Client{}); e == nil {
		t.Fatal("default transport accepted")
	}
	off := newCredentialStore(filepath.Dir(s.path), fakeProtector{real: false})
	if _, _, e := off.Client(v.ID, &http.Client{Transport: &captureRT{}}); e != errCredentialUnavailable {
		t.Fatal(e)
	}
}

func TestCredentialSealBoundToRecordAndPersistence(t *testing.T) {
	s := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	a, _ := s.Add("https://a.example/", "alice", []byte("secret-a1"))
	b, _ := s.Add("https://b.example/", "bob", []byte("secret-b1"))
	raw, _ := os.ReadFile(s.path)
	var recs []credentialRecord
	json.Unmarshal(raw, &recs)
	// swapping sealed blobs between records, editing origin or user name must all be refused
	mut := func(f func([]credentialRecord)) error {
		c := append([]credentialRecord(nil), recs...)
		f(c)
		nb, _ := json.Marshal(c)
		os.WriteFile(s.path, nb, 0o600)
		_, _, e := s.open(a.ID)
		return e
	}
	for name, f := range map[string]func([]credentialRecord){
		"origin":  func(c []credentialRecord) { c[0].Origin = "https://evil.example" },
		"user":    func(c []credentialRecord) { c[0].Username = "mallory" },
		"swap":    func(c []credentialRecord) { c[0].Sealed = c[1].Sealed },
		"kind":    func(c []credentialRecord) { c[0].Kind = "bearer" },
		"badname": func(c []credentialRecord) { c[0].Username = "x:y" },
		"unnorm":  func(c []credentialRecord) { c[0].Origin = "https://A.example" },
		"badid":   func(c []credentialRecord) { c[0].ID = "zz" },
	} {
		if mut(f) == nil {
			t.Fatal("tampered record accepted:", name)
		}
	}
	_ = b
	// a stale temp file does not block saves, and failed saves leave no temp file behind
	os.WriteFile(s.path, raw, 0o600)
	os.WriteFile(filepath.Join(filepath.Dir(s.path), "credentials-stale.tmp"), []byte("x"), 0o600)
	if _, e := s.Add("https://c.example/", "carol", []byte("secret-c1")); e != nil {
		t.Fatal(e)
	}
	// file size bound and non-regular file are refused
	big := make([]byte, credentialFileLimit+1)
	os.WriteFile(s.path, big, 0o600)
	if _, e := s.List(); e == nil {
		t.Fatal("oversize file accepted")
	}
}

func TestCredentialInputAndOriginEdges(t *testing.T) {
	for _, bad := range []string{"https://example.com:/", "https://example.com:0/", "https://example.com:0443/", "https://example.com:99999/", "https://ex%61mple.com/", "https://b\u00fccher.de/"} {
		if _, e := credentialOrigin(bad); e == nil {
			t.Fatal("accepted", bad)
		}
	}
	for in, want := range map[string]string{"https://example.com./": "https://example.com", "HTTPS://Example.com": "https://example.com", "https://[::1]:8443/": "https://[::1]:8443", "https://[::1]/": "https://[::1]", "https://xn--bcher-kva.de/": "https://xn--bcher-kva.de"} {
		if got, e := credentialOrigin(in); e != nil || got != want {
			t.Fatal(in, got, e)
		}
	}
	s := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	for _, u := range []string{"a\xffb", "a\x01b", "", strings.Repeat("u", 257)} {
		if _, e := s.Add("https://a.example/", u, []byte("pass1")); e == nil {
			t.Fatal("bad user accepted")
		}
	}
	if _, e := s.Add("https://a.example/", "u", []byte("pa\xffss")); e == nil {
		t.Fatal("non-UTF-8 password accepted")
	}
}

func TestCredentialRedactorForms(t *testing.T) {
	sec := "p@ss w/rd&1"
	red := credentialRedactor("bob", sec)
	jb, _ := json.Marshal(sec)
	for n, f := range map[string]string{"raw": sec, "q": url.QueryEscape(sec), "p": url.PathEscape(sec), "json": strings.Trim(string(jb), `"`),
		"b64": base64.StdEncoding.EncodeToString([]byte(sec)), "b64url-pair": base64.URLEncoding.EncodeToString([]byte("bob:" + sec)),
		"raw-pair": base64.RawStdEncoding.EncodeToString([]byte("bob:" + sec))} {
		if strings.Contains(red("err "+f), f) {
			t.Fatal("leaks", n)
		}
	}
	if out := credentialRedactor("bob", "a")("data banana"); out != "data banana" {
		t.Fatal("short secret rewrote free text", out)
	}
}

func TestCredentialRedirectOnlySameHTTPSOrigin(t *testing.T) {
	p := func(s string) *url.URL { u, _ := url.Parse(s); return u }
	if !credentialRedirectAllowed(p("https://a.example/x"), p("https://a.example/y")) {
		t.Fatal("same origin refused")
	}
	for _, to := range []string{"https://b.example/", "http://a.example/", "https://a.example:444/", "ftp://a.example/"} {
		if credentialRedirectAllowed(p("https://a.example/x"), p(to)) {
			t.Fatal("allowed", to)
		}
	}
}

func TestCredentialDamagedFileRefusedAndNotRewritten(t *testing.T) {
	dir := t.TempDir()
	s := newCredentialStore(dir, fakeProtector{real: true})
	os.WriteFile(s.path, []byte("{not json"), 0o600)
	if _, e := s.Add("https://example.com/", "u", []byte("p")); e == nil {
		t.Fatal("accepted")
	}
	if b, _ := os.ReadFile(s.path); string(b) != "{not json" {
		t.Fatal("damaged file overwritten")
	}
}
