package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"
)

// Manifest review through a saved MANUAL proxy (HTTP or SOCKS5 proxy URL, no login details).
//
// Sail resolves the host name itself, applies the public-address policy to every answer, and asks the proxy to connect
// to the numeric address it checked. TLS then runs inside the tunnel against the original host name, so certificate
// checks are unchanged. The proxy never sees a name to resolve, so its own DNS view is not used. Every connection is
// new (no reuse), so each redirect hop is checked again against the address actually dialed. There is no fallback to
// a direct connection: any proxy failure ends the review. System, PAC and environment modes are not handled here and stay refused.

var errManifestReviewNoProxy = errors.New("This site is on the saved No-proxy list, so a review through the proxy would connect directly. Choose Direct in Direct-file proxy settings to review it.")

var errManifestReviewProxyFailed = errors.New("The manifest could not be read through the saved proxy")

// Test seams, nil in production.
var manifestReviewTestLookup func(context.Context, string) ([]netip.Addr, error)
var manifestReviewTestTLS *tls.Config

// manifestReviewProxyURL returns the proxy a manual setting would use for https requests, or nil with false when the
// review cannot be proxied (not manual, or no usable proxy URL).
func manifestReviewProxyURL(p DownloadProxy, overrideSocks5hDNS bool) (*url.URL, bool) {
	n, e := normalizeDownloadProxy(p)
	if e != nil || n.Mode != "manual" {
		return nil, false
	}
	raw := n.URL
	if n.HTTPSURL != "" {
		raw = n.HTTPSURL
	}
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" {
		return nil, false
	}
	switch u.Scheme {
	case "http", "socks5":
		return u, true
	case "socks5h":
		// socks5h tells the user the proxy resolves names. Resolving locally replaces that meaning, so it needs its own explicit opt-in.
		return u, overrideSocks5hDNS
	}
	return nil, false
}

func httpConnectTunnel(ctx context.Context, proxyHost, target string) (net.Conn, error) {
	d := net.Dialer{Timeout: 20 * time.Second}
	c, e := d.DialContext(ctx, "tcp", proxyHost)
	if e != nil {
		return nil, e
	}
	ok := false
	defer func() {
		if !ok {
			c.Close()
		}
	}()
	if dl, has := ctx.Deadline(); has {
		c.SetDeadline(dl)
	} else {
		c.SetDeadline(time.Now().Add(20 * time.Second))
	}
	stop := context.AfterFunc(ctx, func() { c.SetDeadline(time.Now()) })
	defer stop()
	if _, e = c.Write([]byte("CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n\r\n")); e != nil {
		return nil, e
	}
	br := bufio.NewReaderSize(c, 4096)
	resp, e := http.ReadResponse(br, &http.Request{Method: "CONNECT"})
	if e != nil {
		return nil, e
	}
	if resp.StatusCode != 200 || br.Buffered() != 0 {
		return nil, errManifestReviewProxyFailed
	}
	c.SetDeadline(time.Time{})
	ok = true
	return c, nil
}

func manifestReviewProxyDial(p DownloadProxy, u *url.URL) func(context.Context, string, string) (net.Conn, error) {
	skip := noProxyEntries(p.NoProxy)
	return func(ctx context.Context, _, addr string) (net.Conn, error) {
		host, port, e := net.SplitHostPort(addr)
		if e != nil {
			return nil, errStreamGuardTarget
		}
		raw, e := tcpForReview(ctx, host, port, u, skip)
		if e != nil {
			return nil, e
		}
		cfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
		if manifestReviewTestTLS != nil {
			cfg = manifestReviewTestTLS.Clone()
			cfg.ServerName = host
		}
		tc := tls.Client(raw, cfg)
		hs, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if e = tc.HandshakeContext(hs); e != nil {
			raw.Close()
			return nil, e
		}
		return tc, nil
	}
}

func tcpForReview(ctx context.Context, host, port string, u *url.URL, skip []string) (net.Conn, error) {
	if noProxyMatch(skip, host) {
		// The saved No-proxy list would send this host direct. This review never silently bypasses the proxy it asked
		// the owner about, so it refuses instead of connecting directly.
		return nil, errManifestReviewNoProxy
	}
	lookup := streamGuardLookup
	if manifestReviewTestLookup != nil {
		lookup = manifestReviewTestLookup
	}
	endpoints, e := resolveGrabberEndpoints(ctx, host, port, lookup)
	if e != nil {
		return nil, errStreamGuardTarget
	}
	var last error
	for _, ep := range endpoints {
		var c net.Conn
		if u.Scheme == "http" {
			c, e = httpConnectTunnel(ctx, u.Host, ep)
		} else {
			c, e = dialDownloadSOCKS(ctx, u.Host, ep, 20*time.Second)
		}
		if e == nil {
			return c, nil
		}
		last = e
	}
	if last == nil {
		last = errManifestReviewProxyFailed
	}
	return nil, last
}

func proxiedReviewClient(p DownloadProxy, overrideSocks5hDNS bool) (*http.Client, bool) {
	u, ok := manifestReviewProxyURL(p, overrideSocks5hDNS)
	if !ok {
		return nil, false
	}
	c := httpsOnlyReviewClient()
	c.Transport = &http.Transport{Proxy: nil, DialTLSContext: manifestReviewProxyDial(p, u), DisableKeepAlives: true, DisableCompression: true, ResponseHeaderTimeout: 100 * time.Second, ForceAttemptHTTP2: false, TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}
	return c, true
}

// manifestReviewMode tells the page which hint is true for the saved proxy: direct (no proxy applies), consent (a manual
// HTTP or SOCKS5 proxy, review needs the notice), consent-socks5h (also needs the separate override box) or refused.
func manifestReviewMode(p DownloadProxy) string {
	if manifestReviewDirectAllowed(p) {
		return "direct"
	}
	if _, ok := manifestReviewProxyURL(p, false); ok {
		return "consent"
	}
	if _, ok := manifestReviewProxyURL(p, true); ok {
		return "consent-socks5h"
	}
	return "refused"
}
