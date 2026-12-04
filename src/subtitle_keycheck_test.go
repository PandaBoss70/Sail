package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckSubKey(t *testing.T) {
	oS, oD, oO := subSourceBase, subDLBase, openSubBase
	defer func() { subSourceBase, subDLBase, openSubBase = oS, oD, oO }()
	mk := func(h http.HandlerFunc) string { return httptest.NewServer(h).URL }
	good := "goodkey123"
	ss := mk(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("X-API-Key") {
		case good:
			w.Write([]byte(`{"data":[]}`))
		case "downkey123":
			w.WriteHeader(503)
		default:
			w.WriteHeader(401)
		}
	})
	subSourceBase = ss
	os_ := mk(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Api-Key") {
		case good:
			w.WriteHeader(401)
		case "limitkey123":
			w.WriteHeader(429)
		default:
			w.WriteHeader(403)
		}
	})
	openSubBase = os_
	sd := mk(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("api_key") {
		case good:
			w.Write([]byte(`{"status":true,"subtitles":[]}`))
		case "weirdkey123":
			w.Write([]byte(`<html>`))
		default:
			w.Write([]byte(`{"status":false,"error":"Invalid API key"}`))
		}
	})
	subDLBase = sd
	cases := []struct{ svc, key, want string }{
		{"subsource", good, keyValid}, {"subsource", "badkey1234", keyInvalid}, {"subsource", "downkey123", keyUnreachable},
		{"opensubtitles", good, keyValid}, {"opensubtitles", "badkey1234", keyInvalid}, {"opensubtitles", "limitkey123", keyUnreachable},
		{"subdl", good, keyValid}, {"subdl", "badkey1234", keyInvalid}, {"subdl", "weirdkey123", keyUnreachable},
	}
	for _, c := range cases {
		if got := checkSubKey(t.Context(), c.svc, c.key); got != c.want {
			t.Errorf("%s %s: got %s want %s", c.svc, c.key, got, c.want)
		}
	}
	subSourceBase = "http://127.0.0.1:1"
	if got := checkSubKey(t.Context(), "subsource", good); got != keyUnreachable {
		t.Errorf("network failure: %s", got)
	}
}
