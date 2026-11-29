package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The worked example of RFC 2617 section 3.5 (MD5, qop auth).
func TestDigestAuthorizationMatchesRFCExample(t *testing.T) {
	c, ok := parseDigestChallenge(`Digest realm="testrealm@host.com", qop="auth,auth-int", nonce="dcd98b7102dd2f0e8b11d0f600bfb0c093", opaque="5ccc069c403ebaf9f0171e9517f40e41"`)
	if !ok {
		t.Fatal("challenge not parsed")
	}
	got, ok := digestAuthorization(c, "GET", "/dir/index.html", "Mufasa", "Circle Of Life", "0a4f113b", 1)
	if !ok {
		t.Fatal("unsupported")
	}
	for _, want := range []string{`response="6629fae49393a05397450978507c4ef1"`, `nc=00000001`, `qop=auth`, `cnonce="0a4f113b"`, `opaque="5ccc069c403ebaf9f0171e9517f40e41"`} {
		if !contains(got, want) {
			t.Fatal("missing", want, got)
		}
	}
	if _, ok := parseDigestChallenge(`Basic realm="x"`); ok {
		t.Fatal("basic is not digest")
	}
	if _, ok := digestAuthorization(digestChallenge{nonce: "n", algorithm: "SHA-512-256"}, "GET", "/", "u", "p", "c", 1); ok {
		t.Fatal("unsupported algorithm answered")
	}
}

func contains(s, sub string) bool {
	return len(sub) > 0 && len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}

func TestAnswerDigestOnlyWhenEnabledAndNoBasic(t *testing.T) {
	r := httptest.NewRecorder()
	r.Header().Add("WWW-Authenticate", `Digest realm="r", nonce="abc", qop="auth"`)
	r.WriteHeader(401)
	resp := r.Result()
	req, _ := http.NewRequest("GET", "http://example.test/f.zip?x=1", nil)
	digestAuthEnabled.Store(false)
	if answerDigest(resp, req, "u", "p") != "" {
		t.Fatal("setting off must not answer")
	}
	digestAuthEnabled.Store(true)
	defer digestAuthEnabled.Store(false)
	if v := answerDigest(resp, req, "u", "p"); v == "" || !contains(v, `uri="/f.zip?x=1"`) {
		t.Fatal("not answered", v)
	}
	r2 := httptest.NewRecorder()
	r2.Header().Add("WWW-Authenticate", `Basic realm="r"`)
	r2.Header().Add("WWW-Authenticate", `Digest realm="r", nonce="abc"`)
	r2.WriteHeader(401)
	if answerDigest(r2.Result(), req, "u", "p") != "" {
		t.Fatal("must not answer when Basic is offered")
	}
}

func TestSavedLoginAnswersDigestOnlyServerWhenAllowed(t *testing.T) {
	secret := throwaway()
	var seen []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := r.Header.Get("Authorization")
		seen = append(seen, a)
		if len(a) > 7 && a[:7] == "Digest " {
			w.Write([]byte("ok"))
			return
		}
		w.Header().Set("WWW-Authenticate", `Digest realm="files", nonce="n1", qop="auth"`)
		w.WriteHeader(401)
	}))
	defer srv.Close()
	s := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	v, _ := s.Add(srv.URL, "bob", []byte(secret))
	c, _, e := s.Client(v.ID, srv.Client())
	if e != nil {
		t.Fatal(e)
	}
	digestAuthEnabled.Store(false)
	r, e := c.Get(srv.URL + "/f.bin")
	if e != nil || r.StatusCode != 401 {
		t.Fatal("setting off: expected 401", e)
	}
	r.Body.Close()
	digestAuthEnabled.Store(true)
	defer digestAuthEnabled.Store(false)
	seen = nil
	r, e = c.Get(srv.URL + "/f.bin")
	if e != nil || r.StatusCode != 200 {
		t.Fatal("setting on: expected the digest answer to succeed", e, r)
	}
	r.Body.Close()
	if len(seen) != 2 || !contains(seen[1], `username="bob"`) || contains(seen[1], secret) {
		t.Fatal("unexpected requests", seen)
	}
}
