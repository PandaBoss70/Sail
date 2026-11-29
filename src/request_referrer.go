package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// Apply the browser's referring-page hint without forwarding credentials or
// cross-origin path/query tokens. Match strict-origin-when-cross-origin.
type referrerContextKey struct{}

func referrerOrigin(u *url.URL) string {
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return strings.ToLower(u.Scheme + "://" + u.Hostname() + ":" + port)
}
func setDownloadReferrer(req *http.Request, raw string) {
	*req = *req.WithContext(context.WithValue(req.Context(), referrerContextKey{}, raw))
	req.Header.Del("Referer")
	applyBrowserCookies(req)
	ref, e := url.Parse(raw)
	if e != nil || ref.User != nil || ref.Hostname() == "" || (ref.Scheme != "http" && ref.Scheme != "https") {
		return
	}
	if ref.Scheme == "https" && req.URL.Scheme != "https" {
		return
	}
	ref.Fragment = ""
	if referrerOrigin(ref) != referrerOrigin(req.URL) {
		ref.Path = "/"
		ref.RawPath = ""
		ref.RawQuery = ""
		ref.ForceQuery = false
	}
	req.Header.Set("Referer", ref.String())
}
func downloadRedirect(req *http.Request, via []*http.Request) error {
	if e := safeTransferRedirect(req, via); e != nil {
		return e
	}
	// Go may replace Referer with the previous download URL. That URL can hold a
	// one-use token. Re-apply the original page policy, never the download URL.
	// Go copies a Cookie header to another port or a sub-domain of the same name. Remembered sign-in cookies belong to one
	// exact host, so the header is dropped here and re-added below only when this exact host has its own.
	req.Header.Del("Cookie")
	if len(via) > 0 {
		raw, _ := via[0].Context().Value(referrerContextKey{}).(string)
		setDownloadReferrer(req, raw)
	}
	return nil
}
