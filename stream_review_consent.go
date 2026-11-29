package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Per-review consent for a proxied manifest review. The review looks up the site name on this computer's own DNS, which a
// user who saved a proxy may not expect. So the click that starts it must follow a disclosure, and the consent covers one
// review of one address under the proxy setting that was shown. It is single-use, short-lived and never saved.

type reviewConsentInfo struct {
	Token, Host, Port, ProxyScheme, ProxyHost string
	Socks5hOverride                           bool
}

type reviewConsentEntry struct {
	binding string
	expires time.Time
}

var reviewConsents = struct {
	sync.Mutex
	m map[string]reviewConsentEntry
}{m: map[string]reviewConsentEntry{}}

var reviewConsentNow = time.Now

const reviewConsentTTL = 2 * time.Minute

var errReviewConsent = errors.New("Confirm the proxy lookup notice before reviewing through a proxy")

// The consent binds the full initial https origin (host and port), the saved proxy setting and the override flag.
func reviewConsentBinding(host, port string, p DownloadProxy, override bool) (string, *url.URL, bool) {
	u, ok := manifestReviewProxyURL(p, override)
	if !ok || host == "" || port == "" {
		return "", nil, false
	}
	n, _ := normalizeDownloadProxy(p)
	return settingsToken([]interface{}{strings.ToLower(host), port, n, override}), u, true
}

func reviewConsentOrigin(raw string) (host, port string, ok bool) {
	u, e := url.Parse(strings.TrimSpace(raw))
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return "", "", false
	}
	port = u.Port()
	if port == "" {
		port = "443"
	}
	return strings.ToLower(u.Hostname()), port, true
}

func issueReviewConsent(raw string, p DownloadProxy, override bool) (reviewConsentInfo, error) {
	host, port, ok := reviewConsentOrigin(raw)
	if !ok {
		return reviewConsentInfo{}, errors.New("Manifest review needs an https:// link without embedded passwords")
	}
	binding, pu, ok := reviewConsentBinding(host, port, p, override)
	if !ok {
		return reviewConsentInfo{}, errManifestReviewProxy
	}
	if noProxyMatch(noProxyEntries(p.NoProxy), host) {
		return reviewConsentInfo{}, errManifestReviewNoProxy
	}
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return reviewConsentInfo{}, e
	}
	token := hex.EncodeToString(b[:])
	now := reviewConsentNow()
	reviewConsents.Lock()
	defer reviewConsents.Unlock()
	for k, v := range reviewConsents.m {
		if now.After(v.expires) {
			delete(reviewConsents.m, k)
		}
	}
	if len(reviewConsents.m) >= 8 {
		return reviewConsentInfo{}, errors.New("Too many pending review notices. Try again in a moment")
	}
	reviewConsents.m[token] = reviewConsentEntry{binding, now.Add(reviewConsentTTL)}
	return reviewConsentInfo{Token: token, Host: host, Port: port, ProxyScheme: pu.Scheme, ProxyHost: pu.Host, Socks5hOverride: override}, nil
}

// consumeReviewConsent removes the token whether or not it matches, so a wrong guess cannot be retried.
func consumeReviewConsent(token, raw string, p DownloadProxy, override bool) bool {
	host, port, ok := reviewConsentOrigin(raw)
	if !ok || token == "" {
		return false
	}
	binding, _, ok := reviewConsentBinding(host, port, p, override)
	reviewConsents.Lock()
	e, found := reviewConsents.m[token]
	delete(reviewConsents.m, token)
	reviewConsents.Unlock()
	return found && ok && e.binding == binding && !reviewConsentNow().After(e.expires)
}
