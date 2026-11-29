package main

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// systemProxyAvailable gates the Windows system proxy mode off: an active VPN or
// dial-up connection's own settings cannot be detected yet, so the effective
// configuration is uncertain. Tests of the resolver enable it explicitly.
var systemProxyAvailable = false

// HTTPSURL is an optional separate proxy for https:// requests in manual mode. It must be an http:// proxy and needs URL to be http:// too.
type DownloadProxy struct {
	Mode, URL string
	HTTPSURL  string `json:",omitempty"`
	// NoProxy lists servers that connect directly in manual mode, one entry per line (see normalizeNoProxy).
	NoProxy string `json:",omitempty"`
	// CredentialID and HTTPSCredentialID name saved proxy logins (proxy_login_store.go) for URL and HTTPSURL. They are
	// device-local references: never part of a sync policy, never sent to the page, never exported. Empty means no login.
	CredentialID      string `json:",omitempty"`
	HTTPSCredentialID string `json:",omitempty"`
}

func validProxyLoginID(id string) bool {
	if len(id) != 24 {
		return false
	}
	_, e := hex.DecodeString(id)
	return e == nil
}

// withoutLogins is the proxy setting with its login references removed.
func (p DownloadProxy) withoutLogins() DownloadProxy {
	p.CredentialID, p.HTTPSCredentialID = "", ""
	return p
}

func normalizeDownloadProxy(p DownloadProxy) (DownloadProxy, error) {
	if p.Mode == "" {
		p.Mode = "environment"
	}
	if p.Mode == "system" && !systemProxyAvailable {
		return p, errors.New("Windows system proxy mode is unavailable until active VPN and dial-up settings can be detected")
	}
	if p.Mode != "environment" && p.Mode != "direct" && p.Mode != "manual" && p.Mode != "system" {
		return p, errors.New("Choose environment, direct, or manual proxy")
	}
	p.URL = strings.TrimSpace(p.URL)
	if p.Mode != "manual" {
		p.URL = ""
		p.HTTPSURL = ""
		p.NoProxy = ""
		p.CredentialID, p.HTTPSCredentialID = "", ""
		return p, nil
	}
	cleaned, e := cleanProxyURL(p.URL, true)
	if e != nil {
		return p, e
	}
	p.URL = cleaned
	p.HTTPSURL = strings.TrimSpace(p.HTTPSURL)
	if p.HTTPSURL != "" {
		if !strings.HasPrefix(p.URL, "http://") {
			return p, errors.New("A separate HTTPS proxy needs an HTTP proxy above, not SOCKS5")
		}
		h, e := cleanProxyURL(p.HTTPSURL, false)
		if e != nil {
			return p, errors.New("Enter the HTTPS proxy as an http:// address with host and port, without login details")
		}
		p.HTTPSURL = h
	}
	np, e := normalizeNoProxy(p.NoProxy)
	if e != nil {
		return p, e
	}
	p.NoProxy = np
	if p.CredentialID != "" || p.HTTPSCredentialID != "" {
		if !proxyLoginEnabled {
			return p, errProxyLoginOff
		}
		if (p.CredentialID != "" && !validProxyLoginID(p.CredentialID)) || (p.HTTPSCredentialID != "" && !validProxyLoginID(p.HTTPSCredentialID)) {
			return p, errProxyLoginDamaged
		}
		if p.HTTPSCredentialID != "" && p.HTTPSURL == "" {
			return p, errors.New("A login for the separate HTTPS proxy needs that proxy address")
		}
	}
	return p, nil
}
func cleanProxyURL(raw string, allowSocks bool) (string, error) {
	bad := errors.New("Enter an HTTP or SOCKS5 proxy URL with host and port, without login details")
	if len(raw) > 2048 {
		return "", bad
	}
	u, e := url.Parse(raw)
	if e != nil || !(u.Scheme == "http" || (allowSocks && (u.Scheme == "socks5" || u.Scheme == "socks5h"))) || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return "", bad
	}
	port, e := strconv.Atoi(u.Port())
	if e != nil || port < 1 || port > 65535 {
		return "", bad
	}
	for _, c := range u.Hostname() {
		if c <= 32 || c >= 127 || strings.ContainsRune("/\\@?#", c) {
			return "", bad
		}
	}
	return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), strconv.Itoa(port)), nil
}
func (a *App) saveDownloadProxy(p DownloadProxy) error {
	p, e := normalizeDownloadProxy(p)
	if e != nil {
		return e
	}
	if p.CredentialID != "" || p.HTTPSCredentialID != "" {
		// The named logins must exist and belong to exactly these proxy addresses before the setting is kept.
		if _, e = proxyAuthWith(a.proxyLoginStoreHeld(), p); e != nil {
			return e
		}
	}
	old := a.state.DownloadProxy
	a.state.DownloadProxy = p
	if e = a.save(); e != nil {
		a.state.DownloadProxy = old
		return e
	}
	return nil
}

// transferTestTLS lets tests trust a local test server's certificate. It is nil in every real run and nothing else
// reads it; it does not change addresses, proxies or redirects.
var transferTestTLS *tls.Config

// proxyAuth is a login for the saved manual proxies. Nothing stores or supplies one yet: it exists so the transport can be
// tested with a fixture proxy. An empty value means no proxy login, which is today's behavior everywhere.
type proxyAuth struct{ HTTPUser, HTTPPass, HTTPSUser, HTTPSPass, SOCKSUser, SOCKSPass string }

// String and GoString keep a login out of any log line or error built from the value.
func (proxyAuth) String() string   { return "proxyAuth{redacted}" }
func (proxyAuth) GoString() string { return "proxyAuth{redacted}" }

// proxyRefusalError turns the standard library's CONNECT 407 failure into the distinct proxy-login message.
func proxyRefusalError(e error) error {
	if e != nil && strings.Contains(e.Error(), "Proxy Authentication Required") {
		return errProxyLoginRefused
	}
	return e
}

var errProxyLoginRefused = errors.New("The proxy refused the login. Check the login saved for this proxy")
var errProxyLoginInvalid = errors.New("The proxy login is not valid")

// proxyLoginInvalid refuses a login that would be reinterpreted on the wire instead of being sent as typed. A Basic user name
// cannot hold a colon (the header would split there), a password needs a user name, and control characters never belong in a
// header. SOCKS5 has no colon limit; it only has the 255-byte fields.
func proxyLoginInvalid(user, pass string, basic bool) error {
	if user == "" && pass != "" {
		return errProxyLoginInvalid
	}
	if basic && strings.Contains(user, ":") {
		return errProxyLoginInvalid
	}
	if !basic && (len(user) > 255 || len(pass) > 255) {
		return errProxyLoginInvalid
	}
	for _, r := range user + pass {
		if r < 0x20 || r == 0x7f {
			return errProxyLoginInvalid
		}
	}
	return nil
}

func transferClientForProxy(p DownloadProxy) *http.Client {
	// This builder has no login store. A setting that names a saved login must go through App.transferClientFor, so it
	// is refused here instead of being used without its login.
	if p.CredentialID != "" || p.HTTPSCredentialID != "" {
		return &http.Client{Transport: proxyFailureTransport{errProxyLoginMismatch}}
	}
	return transferClientForProxyAuth(p, proxyAuth{})
}

// transferClientForProxyAuth attaches the login to the saved proxy address only (HTTP proxies: Proxy-Authorization from the
// proxy URL, sent to that proxy on CONNECT and on plain forwarding). It applies in manual mode and never to an origin: a
// NoProxy host is reached directly and gets no proxy header.
func transferClientForProxyAuth(p DownloadProxy, auth proxyAuth) *http.Client {
	if e := proxyLoginInvalid(auth.HTTPUser, auth.HTTPPass, true); e != nil {
		return &http.Client{Transport: proxyFailureTransport{e}}
	}
	if e := proxyLoginInvalid(auth.HTTPSUser, auth.HTTPSPass, true); e != nil {
		return &http.Client{Transport: proxyFailureTransport{e}}
	}
	if e := proxyLoginInvalid(auth.SOCKSUser, auth.SOCKSPass, false); e != nil {
		return &http.Client{Transport: proxyFailureTransport{e}}
	}
	proxy := http.ProxyFromEnvironment
	normalizedPolicy, policyError := normalizeDownloadProxy(p)
	if policyError != nil {
		return &http.Client{Transport: proxyFailureTransport{policyError}}
	}
	p = normalizedPolicy
	switch p.Mode {
	case "system":
		proxy = systemProxyResolver(readWindowsProxySettings)
	case "direct":
		proxy = nil
	case "manual":
		u, _ := url.Parse(p.URL)
		hu := u
		if p.HTTPSURL != "" {
			hu, _ = url.Parse(p.HTTPSURL)
		}
		if auth.HTTPUser != "" && u.Scheme == "http" {
			c := *u
			c.User = url.UserPassword(auth.HTTPUser, auth.HTTPPass)
			u = &c
		}
		if p.HTTPSURL != "" {
			if auth.HTTPSUser != "" && hu.Scheme == "http" {
				c := *hu
				c.User = url.UserPassword(auth.HTTPSUser, auth.HTTPSPass)
				hu = &c
			}
		} else {
			hu = u
		}
		skip := noProxyEntries(p.NoProxy)
		proxy = func(r *http.Request) (*url.URL, error) {
			if noProxyMatch(skip, r.URL.Hostname()) {
				return nil, nil
			}
			if r.URL.Scheme == "https" {
				return hu, nil
			}
			return u, nil
		}
	}
	dial := (&net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	if p.Mode == "manual" {
		u, _ := url.Parse(p.URL)
		if u.Scheme == "socks5" || u.Scheme == "socks5h" {
			proxy = nil
			skip := noProxyEntries(p.NoProxy)
			direct := dial
			dial = func(ctx context.Context, network, address string) (net.Conn, error) {
				if h, _, e := net.SplitHostPort(address); e == nil && noProxyMatch(skip, h) {
					return direct(ctx, network, address)
				}
				return dialDownloadSOCKSAuth(ctx, u.Host, address, 20*time.Second, auth.SOCKSUser, auth.SOCKSPass)
			}
		}
	} else if proxy != nil {
		selectProxy := proxy
		proxy = func(r *http.Request) (*url.URL, error) {
			u, e := selectProxy(r)
			if e == nil && u != nil && (u.Scheme == "socks5" || u.Scheme == "socks5h") {
				return nil, errors.New("Use manual mode for a SOCKS5 proxy")
			}
			return u, e
		}
	}
	return &http.Client{Transport: &http.Transport{Proxy: proxy, DialContext: dial, TLSClientConfig: transferTestTLS, TLSHandshakeTimeout: 20 * time.Second, ResponseHeaderTimeout: 30 * time.Second, IdleConnTimeout: 60 * time.Second}, CheckRedirect: downloadRedirect}
}

type proxyFailureTransport struct{ err error }

func (p proxyFailureTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, p.err }

// proxyAuthFor resolves the saved proxy logins named by the setting. It returns the empty value when none is named. An ID
// that cannot be resolved for exactly its proxy address is an error: the caller must not make the request.
func (a *App) proxyAuthFor(p DownloadProxy) (proxyAuth, error) {
	if p.CredentialID == "" && p.HTTPSCredentialID == "" {
		return proxyAuth{}, nil
	}
	return proxyAuthWith(a.proxyLoginStore(), p)
}

func proxyAuthWith(st *proxyLoginStore, p DownloadProxy) (proxyAuth, error) {
	var out proxyAuth
	if p.CredentialID == "" && p.HTTPSCredentialID == "" {
		return out, nil
	}
	n, e := normalizeDownloadProxy(p)
	if e != nil {
		return out, e
	}
	if n.Mode != "manual" {
		return out, errProxyLoginMismatch
	}
	if n.CredentialID != "" {
		u, pw, e := st.Resolve(n.CredentialID, n.URL)
		if e != nil {
			return out, e
		}
		if strings.HasPrefix(n.URL, "http://") {
			out.HTTPUser, out.HTTPPass = u, pw
		} else {
			out.SOCKSUser, out.SOCKSPass = u, pw
		}
	}
	if n.HTTPSCredentialID != "" {
		u, pw, e := st.Resolve(n.HTTPSCredentialID, n.HTTPSURL)
		if e != nil {
			return out, e
		}
		out.HTTPSUser, out.HTTPSPass = u, pw
	}
	return out, nil
}

// transferClientFor builds the client for a saved proxy setting with its saved logins. If a named login cannot be used the
// client refuses every request with that error, so nothing is sent without or with the wrong login.
func (a *App) transferClientFor(p DownloadProxy) *http.Client {
	auth, e := a.proxyAuthFor(p)
	if e != nil {
		return &http.Client{Transport: proxyFailureTransport{e}}
	}
	return transferClientForProxyAuth(p, auth)
}
