package main

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func v9scan(t *testing.T, pw string, links []string) (sailGrabberResult, error) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("User-agent: *\nAllow: /\n"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		s := "<html>"
		for _, l := range links {
			s += `<a href="` + strings.ReplaceAll(l, "SRV", "") + `">x</a>`
		}
		w.Write([]byte(s + "</html>"))
	}))
	defer srv.Close()
	store := newCredentialStore(t.TempDir(), fakeProtector{real: true})
	v, _ := store.Add(srv.URL, "bob", []byte(pw))
	if len(pw) < 4 {
		// EDITED v54 (implementer): a password under 4 characters is refused for scans; no scan runs.
		s := v8session(t, srv, store, "")
		if s.useCredential(store, v.ID) == nil {
			t.Error("short password must be refused for a scan")
		}
		return sailGrabberResult{}, nil
	}
	s := v8session(t, srv, store, v.ID)
	s.scope.Depth = 0
	return s.discover(context.Background())
}

func TestAuditV9ShortAndFormsOfSecretInFindings(t *testing.T) {
	for _, pw := range []string{"s3cretPASS", "abc", "pw9"} {
		b64 := base64.StdEncoding.EncodeToString([]byte("bob:" + pw))
		b64pw := base64.StdEncoding.EncodeToString([]byte(pw))
		links := []string{
			"/dir/" + pw + ".zip", "/dir/" + url.PathEscape(pw) + "/a.zip", "/dir/" + b64 + ".zip", "/dir/" + b64pw + ".zip",
			"/dir/" + strings.ToUpper(pw) + ".zip", "/dir/x" + pw + "y.zip", "/dir/ok.zip",
		}
		res, e := v9scan(t, pw, links)
		t.Logf("pw=%q err=%v omitted=%d auth=%v kept:", pw, e, res.OmittedCredentialLinks, res.Authenticated)
		for _, l := range res.Links {
			t.Log("   kept", l.URL)
		}
	}
}

func TestAuditV9Unicode(t *testing.T) {
	for _, pw := range []string{"é€", "密码", "ñé", "pässw"} {
		b64 := base64.StdEncoding.EncodeToString([]byte("bob:" + pw))
		b64pw := base64.StdEncoding.EncodeToString([]byte(pw))
		links := []string{"/dir/" + url.PathEscape(pw) + ".zip", "/dir/" + url.QueryEscape(pw) + "/a.zip", "/dir/" + b64 + ".zip", "/dir/" + b64pw + ".zip", "/dir/x" + url.PathEscape(pw) + "y.zip", "/dir/ok.zip"}
		res, e := v9scan(t, pw, links)
		t.Logf("pw=%q bytes=%d runes=%d err=%v omitted=%d", pw, len(pw), len([]rune(pw)), e, res.OmittedCredentialLinks)
		for _, l := range res.Links {
			t.Log("   kept", l.URL)
		}
	}
}
