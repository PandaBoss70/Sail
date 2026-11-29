package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNoProxyNormalizeAndMatch(t *testing.T) {
	n, e := normalizeNoProxy(" Example.COM.\n*.Corp.Example.com, 10.0.0.5;example.com\r\n")
	if e != nil || n != "example.com\n*.corp.example.com\n10.0.0.5" {
		t.Fatal(n, e)
	}
	for _, bad := range []string{"*", "*.com", "*.example.*", "a*", "ex ample.com", "http://x.com", "x.com:80", "a..b.com", "[::1]", "a/b.com", "-*.c", strings.Repeat("a", 250) + ".b.com", "a*a*a*a*a*a*a*a*a*a.b.com"} {
		if _, e := normalizeNoProxy(bad); e == nil {
			t.Fatal("accepted", bad)
		}
	}
	if _, e := normalizeNoProxy(strings.Repeat("h.example.com\n", 5) + func() string {
		var b strings.Builder
		for i := 0; i < 101; i++ {
			b.WriteString("h" + strings.Repeat("a", i%7+1) + string(rune('a'+i%26)) + string(rune('a'+i/26)) + ".test\n")
		}
		return b.String()
	}()); e == nil {
		t.Fatal("more than 100 entries accepted")
	}
	list := noProxyEntries("example.com\n*.corp.example.com\ncdn*.static.test\n10.0.0.5")
	for host, want := range map[string]bool{"example.com": true, "a.b.example.com": true, "notexample.com": false, "x.corp.example.com": true,
		"corp.example.com": true, "cdn7.static.test": true, "cdn.static.test": true, "xcdn7.static.test": false, "10.0.0.5": true, "110.0.0.5": false, "EXAMPLE.com.": true, "": false} {
		if noProxyMatch(list, host) != want {
			t.Fatal(host, want)
		}
	}
	// an IP entry never matches by suffix, and a name entry never matches an IP
	if noProxyMatch(noProxyEntries("0.5"), "10.0.0.5") {
		t.Fatal("suffix matched an IP")
	}
}

func TestNoProxyAdversarialIsFast(t *testing.T) {
	entries := noProxyEntries("a*a*a*a*a*a.b.example.com")
	host := strings.Repeat("a", 240) + ".c.com"
	start := time.Now()
	for i := 0; i < 200; i++ {
		noProxyMatch(entries, host)
	}
	if time.Since(start) > time.Second {
		t.Fatal("matcher is not linear")
	}
	// stored entries that break the limits are ignored at runtime
	bad := []string{strings.Repeat("a*", 20) + ".b.com", strings.Repeat("a", 300) + ".com"}
	if noProxyMatch(bad, strings.Repeat("a", 30)+".b.com") {
		t.Fatal("over-limit stored entry matched")
	}
}

func TestNoProxyManualModeBypassesProxy(t *testing.T) {
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { proxied.Add(1); w.Write([]byte("via-proxy")) }))
	defer proxy.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("direct")) }))
	defer origin.Close()
	u, _ := url.Parse(origin.URL)
	p, e := normalizeDownloadProxy(DownloadProxy{Mode: "manual", URL: proxy.URL, NoProxy: u.Hostname()})
	if e != nil {
		t.Fatal(e)
	}
	c := transferClientForProxy(p)
	defer c.CloseIdleConnections()
	res, e := c.Get(origin.URL)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "direct" || proxied.Load() != 0 {
		t.Fatal("listed host used the proxy", string(b))
	}
	c2 := transferClientForProxy(DownloadProxy{Mode: "manual", URL: proxy.URL})
	defer c2.CloseIdleConnections()
	res, e = c2.Get(origin.URL)
	if e != nil {
		t.Fatal(e)
	}
	b, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "via-proxy" || proxied.Load() != 1 {
		t.Fatal("unlisted host skipped the proxy", string(b))
	}
}

func TestNoProxyNonManualClearedAndInvalidFailsClosed(t *testing.T) {
	n, e := normalizeDownloadProxy(DownloadProxy{Mode: "direct", NoProxy: "example.com"})
	if e != nil || n.NoProxy != "" {
		t.Fatal(n, e)
	}
	bad := DownloadProxy{Mode: "manual", URL: "http://127.0.0.1:9", NoProxy: "*.com"}
	if _, e := normalizeDownloadProxy(bad); e == nil {
		t.Fatal("accepted")
	}
	if _, e := transferClientForProxy(bad).Get("http://example.invalid/"); e == nil {
		t.Fatal("refused policy sent a request")
	}
}

func TestNoProxySOCKSBypassGoesDirect(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("direct")) }))
	defer origin.Close()
	u, _ := url.Parse(origin.URL)
	c := transferClientForProxy(DownloadProxy{Mode: "manual", URL: "socks5://127.0.0.1:1", NoProxy: u.Hostname()})
	defer c.CloseIdleConnections()
	res, e := c.Get(origin.URL)
	if e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	c2 := transferClientForProxy(DownloadProxy{Mode: "manual", URL: "socks5://127.0.0.1:1"})
	if res, e := c2.Get(origin.URL); e == nil {
		res.Body.Close()
		t.Fatal("unlisted host skipped the dead SOCKS proxy")
	}
}
