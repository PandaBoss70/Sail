package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestProxyPerProtocolHTTPSOverride(t *testing.T) {
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("tls-ok")) }))
	defer origin.Close()
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("plain-ok")) }))
	defer plain.Close()
	var plainHits, connects, wrongConnects atomic.Int32
	wrong := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "CONNECT" {
			wrongConnects.Add(1)
		} else {
			plainHits.Add(1)
			w.Write([]byte("via-http-proxy"))
			return
		}
		w.WriteHeader(502)
	}))
	defer wrong.Close()
	tunnel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" {
			w.WriteHeader(400)
			return
		}
		connects.Add(1)
		target, e := net.DialTimeout("tcp", r.Host, time.Second)
		if e != nil {
			w.WriteHeader(502)
			return
		}
		h, _, e := w.(http.Hijacker).Hijack()
		if e != nil {
			target.Close()
			return
		}
		defer h.Close()
		defer target.Close()
		io.WriteString(h, "HTTP/1.1 200 Connection Established\r\n\r\n")
		done := make(chan struct{})
		go func() { io.Copy(target, h); target.Close(); close(done) }()
		io.Copy(h, target)
		h.Close()
		<-done
	}))
	defer tunnel.Close()
	old := transferTestTLS
	transferTestTLS = origin.Client().Transport.(*http.Transport).TLSClientConfig
	defer func() { transferTestTLS = old }()
	c := transferClientForProxy(DownloadProxy{Mode: "manual", URL: wrong.URL, HTTPSURL: tunnel.URL})
	defer c.CloseIdleConnections()
	res, e := c.Get(origin.URL)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "tls-ok" || connects.Load() != 1 || wrongConnects.Load() != 0 {
		t.Fatal("https did not use the override", string(b), connects.Load(), wrongConnects.Load())
	}
	res, e = c.Get("http://example.invalid/x")
	if e != nil {
		t.Fatal(e)
	}
	b, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "via-http-proxy" || plainHits.Load() != 1 || connects.Load() != 1 {
		t.Fatal("http did not use the main proxy", string(b))
	}
	// without an override, https keeps using the main proxy
	c2 := transferClientForProxy(DownloadProxy{Mode: "manual", URL: wrong.URL})
	defer c2.CloseIdleConnections()
	if res, e = c2.Get(origin.URL); e == nil {
		res.Body.Close()
		t.Fatal("expected the failing main proxy to refuse https")
	}
	if wrongConnects.Load() != 1 {
		t.Fatal("main proxy not used for https without override")
	}
}

func TestProxyPerProtocolRefusals(t *testing.T) {
	for _, p := range []DownloadProxy{
		{Mode: "manual", URL: "socks5://127.0.0.1:1080", HTTPSURL: "http://127.0.0.1:8080"},
		{Mode: "manual", URL: "http://127.0.0.1:8080", HTTPSURL: "socks5://127.0.0.1:1080"},
		{Mode: "manual", URL: "http://127.0.0.1:8080", HTTPSURL: "https://127.0.0.1:8080"},
		{Mode: "manual", URL: "http://127.0.0.1:8080", HTTPSURL: "http://u:p@127.0.0.1:8080"},
		{Mode: "manual", URL: "http://127.0.0.1:8080", HTTPSURL: "http://127.0.0.1"},
		{Mode: "manual", URL: "http://127.0.0.1:8080", HTTPSURL: "http://127.0.0.1:8080/x"},
	} {
		if _, e := normalizeDownloadProxy(p); e == nil {
			t.Fatal("accepted", p)
		}
		c := transferClientForProxy(p)
		if _, e := c.Get("http://example.invalid/"); e == nil {
			t.Fatal("client for refused policy sent a request", p)
		}
	}
	n, e := normalizeDownloadProxy(DownloadProxy{Mode: "direct", URL: "http://x:1", HTTPSURL: "http://y:2"})
	if e != nil || n.HTTPSURL != "" || n.URL != "" {
		t.Fatal("non-manual mode must clear both", n, e)
	}
	n, e = normalizeDownloadProxy(DownloadProxy{Mode: "manual", URL: "http://A.test:80", HTTPSURL: " http://B.test:81 "})
	if e != nil || n.HTTPSURL != "http://b.test:81" {
		t.Fatal(n, e)
	}
}

func TestProxyOldStateLoadsWithoutHTTPSURL(t *testing.T) {
	var p DownloadProxy
	if e := json.Unmarshal([]byte(`{"Mode":"manual","URL":"http://127.0.0.1:8080"}`), &p); e != nil || p.HTTPSURL != "" {
		t.Fatal(p, e)
	}
	out, _ := json.Marshal(p)
	if string(out) != `{"Mode":"manual","URL":"http://127.0.0.1:8080"}` {
		t.Fatal("empty override must not change saved form", string(out))
	}
	if _, e := normalizeDownloadProxy(p); e != nil {
		t.Fatal(e)
	}
}
