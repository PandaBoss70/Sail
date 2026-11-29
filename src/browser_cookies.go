package main

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Cookies the browser extension passes along for one download address, so a link that needs the browser's sign-in
// (for example a Google Drive export) can be fetched by Sail. They are kept in memory only: never saved to disk,
// never logged, and sent only to the exact host they were captured for. They expire after 24 hours.
var browserCookies = struct {
	sync.Mutex
	m map[string]browserCookieEntry
}{m: map[string]browserCookieEntry{}}

type browserCookieEntry struct {
	header string
	until  time.Time
}

func rememberBrowserCookies(host, header string) {
	host = strings.ToLower(strings.TrimSpace(host))
	header = strings.TrimSpace(header)
	if host == "" || header == "" || len(header) > 16384 || strings.ContainsAny(header, "\r\n\x00") {
		return
	}
	browserCookies.Lock()
	defer browserCookies.Unlock()
	now := time.Now()
	for k, v := range browserCookies.m {
		if now.After(v.until) {
			delete(browserCookies.m, k)
		}
	}
	if len(browserCookies.m) > 200 {
		return
	}
	browserCookies.m[host] = browserCookieEntry{header: header, until: now.Add(24 * time.Hour)}
}

// applyBrowserCookies adds the remembered cookies to a request whose host matches exactly.
func applyBrowserCookies(req *http.Request) {
	if req == nil || req.URL == nil || req.Header == nil || req.URL.Scheme != "https" {
		return
	}
	browserCookies.Lock()
	e, ok := browserCookies.m[strings.ToLower(req.URL.Host)]
	browserCookies.Unlock()
	if ok && time.Now().Before(e.until) && req.Header.Get("Cookie") == "" {
		req.Header.Set("Cookie", e.header)
	}
}

// Whether cookies are remembered for this address's host. Only a yes or no, never the values.
func browserCookiesKnown(raw string) bool {
	u, e := url.Parse(strings.TrimSpace(raw))
	if e != nil {
		return false
	}
	browserCookies.Lock()
	defer browserCookies.Unlock()
	v, ok := browserCookies.m[strings.ToLower(u.Host)]
	return ok && time.Now().Before(v.until)
}
