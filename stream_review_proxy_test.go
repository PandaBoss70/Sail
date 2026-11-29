package main

import (
	"bufio"
	"context"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
)

const proxyReviewManifest = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=640x360\nlow.m3u8\n"

type reviewProxyFixture struct {
	ln      net.Listener
	mu      sync.Mutex
	targets []string
	status  string
	socks   bool
}

func startReviewProxy(t *testing.T, upstream string, socks bool, status string) *reviewProxyFixture {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	f := &reviewProxyFixture{ln: ln, status: status, socks: socks}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go f.serve(c, upstream)
		}
	}()
	return f
}
func (f *reviewProxyFixture) record(s string) {
	f.mu.Lock()
	f.targets = append(f.targets, s)
	f.mu.Unlock()
}
func (f *reviewProxyFixture) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.targets...)
}
func (f *reviewProxyFixture) serve(c net.Conn, upstream string) {
	defer c.Close()
	br := bufio.NewReader(c)
	if f.socks {
		head := make([]byte, 3)
		if _, e := io.ReadFull(br, head); e != nil {
			return
		}
		c.Write([]byte{5, 0})
		req := make([]byte, 4)
		if _, e := io.ReadFull(br, req); e != nil {
			return
		}
		var target string
		switch req[3] {
		case 1:
			ip := make([]byte, 4)
			io.ReadFull(br, ip)
			target = net.IP(ip).String()
		case 3:
			n, _ := br.ReadByte()
			name := make([]byte, n)
			io.ReadFull(br, name)
			target = string(name)
		default:
			return
		}
		pb := make([]byte, 2)
		io.ReadFull(br, pb)
		f.record(target)
		if f.status != "200" {
			c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
			return
		}
		c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	} else {
		line, e := br.ReadString('\n')
		if e != nil {
			return
		}
		f.record(strings.Fields(line)[1])
		for {
			l, e := br.ReadString('\n')
			if e != nil || l == "\r\n" {
				break
			}
		}
		if f.status != "200" {
			c.Write([]byte("HTTP/1.1 " + f.status + " no\r\nContent-Length: 0\r\n\r\n"))
			return
		}
		c.Write([]byte("HTTP/1.1 200 OK\r\n\r\n"))
	}
	up, e := net.Dial("tcp", upstream)
	if e != nil {
		return
	}
	defer up.Close()
	go io.Copy(up, br)
	io.Copy(c, up)
}

func proxyReviewEnv(t *testing.T, publicIP string) (*httptest.Server, func(string)) {
	var direct int
	var mu sync.Mutex
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		direct++
		mu.Unlock()
		w.Write([]byte(proxyReviewManifest))
	}))
	t.Cleanup(s.Close)
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	manifestReviewTestTLS = s.Client().Transport.(*http.Transport).TLSClientConfig
	_ = pool
	manifestReviewTestLookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr(publicIP)}, nil
	}
	t.Cleanup(func() { manifestReviewTestTLS = nil; manifestReviewTestLookup = nil })
	return s, func(string) {}
}

func TestProxiedManifestReviewHTTPConnectsToCheckedIPLiteral(t *testing.T) {
	s, _ := proxyReviewEnv(t, "93.184.216.34")
	f := startReviewProxy(t, strings.TrimPrefix(s.URL, "https://"), false, "200")
	c, ok := proxiedReviewClient(DownloadProxy{Mode: "manual", URL: "http://" + f.ln.Addr().String()}, false)
	if !ok {
		t.Fatal("manual http proxy refused")
	}
	r, e := reviewStreamManifest(context.Background(), c, "https://example.com/m.m3u8")
	if e != nil || len(r.Variants) != 1 {
		t.Fatal(r, e)
	}
	got := f.seen()
	// The manifest, then the one variant playlist it names, each through the proxy to the checked literal.
	if len(got) != 2 || got[0] != "93.184.216.34:443" || got[1] != got[0] {
		t.Fatal("proxy was asked for", got)
	}
}

func TestProxiedManifestReviewSOCKSConnectsToCheckedIPLiteral(t *testing.T) {
	s, _ := proxyReviewEnv(t, "93.184.216.34")
	f := startReviewProxy(t, strings.TrimPrefix(s.URL, "https://"), true, "200")
	c, ok := proxiedReviewClient(DownloadProxy{Mode: "manual", URL: "socks5://" + f.ln.Addr().String()}, false)
	if !ok {
		t.Fatal("socks proxy refused")
	}
	if _, e := reviewStreamManifest(context.Background(), c, "https://example.com/m.m3u8"); e != nil {
		t.Fatal(e)
	}
	if got := f.seen(); len(got) != 2 || got[0] != "93.184.216.34" || got[1] != got[0] {
		t.Fatal("proxy was asked for", got)
	}
}

func TestProxiedManifestReviewRefusesPrivateAnswerBeforeProxy(t *testing.T) {
	s, _ := proxyReviewEnv(t, "10.0.0.5")
	f := startReviewProxy(t, strings.TrimPrefix(s.URL, "https://"), false, "200")
	c, _ := proxiedReviewClient(DownloadProxy{Mode: "manual", URL: "http://" + f.ln.Addr().String()}, false)
	if _, e := reviewStreamManifest(context.Background(), c, "https://example.com/m.m3u8"); e == nil {
		t.Fatal("private address reviewed")
	}
	if got := f.seen(); len(got) != 0 {
		t.Fatal("proxy contacted", got)
	}
}

func TestProxiedManifestReviewProxyFailureFailsClosedNoDirect(t *testing.T) {
	s, _ := proxyReviewEnv(t, "93.184.216.34")
	for _, socks := range []bool{false, true} {
		f := startReviewProxy(t, strings.TrimPrefix(s.URL, "https://"), socks, "502")
		scheme := "http://"
		if socks {
			scheme = "socks5://"
		}
		c, _ := proxiedReviewClient(DownloadProxy{Mode: "manual", URL: scheme + f.ln.Addr().String()}, false)
		if _, e := reviewStreamManifest(context.Background(), c, "https://example.com/m.m3u8"); e == nil {
			t.Fatal("proxy refusal reviewed", socks)
		}
		if len(f.seen()) != 1 {
			t.Fatal("expected one proxy attempt and no retry", f.seen())
		}
	}
}

func TestProxiedManifestReviewCertificateNameStillChecked(t *testing.T) {
	s, _ := proxyReviewEnv(t, "93.184.216.34")
	manifestReviewTestTLS = nil // real roots: the fixture certificate must not be trusted
	f := startReviewProxy(t, strings.TrimPrefix(s.URL, "https://"), false, "200")
	c, _ := proxiedReviewClient(DownloadProxy{Mode: "manual", URL: "http://" + f.ln.Addr().String()}, false)
	if _, e := reviewStreamManifest(context.Background(), c, "https://example.com/m.m3u8"); e == nil {
		t.Fatal("untrusted certificate accepted")
	}
}

func TestProxiedManifestReviewOnlyManualModes(t *testing.T) {
	for _, p := range []DownloadProxy{{Mode: "direct"}, {Mode: "environment"}, {Mode: "system"}, {Mode: "manual"}, {Mode: "manual", URL: "ftp://x:1"}} {
		if _, ok := proxiedReviewClient(p, false); ok {
			t.Fatal("proxied review allowed for", p)
		}
	}
}

func TestProxiedManifestReviewHostNameMismatchRefused(t *testing.T) {
	s, _ := proxyReviewEnv(t, "93.184.216.34")
	f := startReviewProxy(t, strings.TrimPrefix(s.URL, "https://"), false, "200")
	c, _ := proxiedReviewClient(DownloadProxy{Mode: "manual", URL: "http://" + f.ln.Addr().String()}, false)
	if _, e := reviewStreamManifest(context.Background(), c, "https://wrong-name.example.net/m.m3u8"); e == nil {
		t.Fatal("certificate for another name accepted")
	}
}

func TestProxiedManifestReviewRedirectRechecksNewHost(t *testing.T) {
	var s *httptest.Server
	s = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://internal.example.com/m.m3u8", 302)
	}))
	t.Cleanup(s.Close)
	manifestReviewTestTLS = s.Client().Transport.(*http.Transport).TLSClientConfig
	manifestReviewTestLookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "internal.example.com" {
			return []netip.Addr{netip.MustParseAddr("192.168.1.9")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}
	t.Cleanup(func() { manifestReviewTestTLS = nil; manifestReviewTestLookup = nil })
	f := startReviewProxy(t, strings.TrimPrefix(s.URL, "https://"), false, "200")
	c, _ := proxiedReviewClient(DownloadProxy{Mode: "manual", URL: "http://" + f.ln.Addr().String()}, false)
	if _, e := reviewStreamManifest(context.Background(), c, "https://example.com/m.m3u8"); e == nil {
		t.Fatal("redirect to a private address reviewed")
	}
	if got := f.seen(); len(got) != 1 || got[0] != "93.184.216.34:443" {
		t.Fatal("proxy contacts", got)
	}
}

func TestProxiedManifestReviewSocks5hNeedsSeparateOverride(t *testing.T) {
	p := DownloadProxy{Mode: "manual", URL: "socks5h://127.0.0.1:1080"}
	if _, ok := proxiedReviewClient(p, false); ok {
		t.Fatal("socks5h silently resolved locally")
	}
	if _, ok := proxiedReviewClient(p, true); !ok {
		t.Fatal("explicit override refused")
	}
}
