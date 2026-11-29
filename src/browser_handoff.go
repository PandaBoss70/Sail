package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// These are browser-reported hints, never Sail transfer counters or proof that
// the standalone engine can retrieve this URL without the browser's session.
type BrowserMetadata struct {
	Referrer    string
	URL         string
	OriginalURL string
	Name        string
	MIME        string
	TotalBytes  int64
}

func (a *App) prepareBrowserDownload(w http.ResponseWriter, raw, name, requestID, original, mime string, total *int64, referrers ...string) {
	var hint *BrowserMetadata
	if strings.HasPrefix(requestID, "browser-") {
		if original != "" && validateURL(original) != nil {
			http.Error(w, "Invalid original download URL", 400)
			return
		}
		mime = strings.TrimSpace(mime)
		if len(mime) > 200 || strings.ContainsAny(mime, "\r\n") {
			http.Error(w, "Invalid browser MIME type", 400)
			return
		}
		size := int64(-1)
		if total != nil && *total >= 0 && *total <= 9007199254740991 {
			size = *total
		}
		hint = &BrowserMetadata{URL: strings.TrimSpace(raw), OriginalURL: original, Name: safeName(name), MIME: mime, TotalBytes: size}
	}
	referrer := ""
	if len(referrers) > 0 && referrers[0] != "" {
		if validateURL(referrers[0]) != nil {
			http.Error(w, "Invalid referring page URL", 400)
			return
		}
		referrer = referrers[0]
	}
	if hint == nil && referrer != "" {
		hint = &BrowserMetadata{TotalBytes: -1}
	}
	if hint != nil {
		hint.Referrer = referrer
	}
	a.prepareDownload(w, raw, name, requestID, hint)
}

// The handler already holds a.mu. Never allow browser resumption while Sail
// still owns a running transfer. Partial disk files are deliberately untouched.
func (a *App) returnToBrowser(w http.ResponseWriter, id string) {
	for _, j := range a.state.Jobs {
		if j.ID != id {
			continue
		}
		if j.Running || j.IsVideo || !(strings.HasPrefix(j.RequestID, "browser-") || strings.HasPrefix(j.RequestID, "link-")) || !(j.Status == "pending" || j.Status == "error" || j.Status == "paused" || j.Status == "canceled") || j.Decision == "cancel" {
			http.Error(w, "Stop the Sail transfer before returning it to the browser", 400)
			return
		}
		status, decision := j.Status, j.Decision
		j.Status = "canceled"
		j.Decision = "browser"
		if e := a.save(); e != nil {
			j.Status = status
			j.Decision = decision
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]string{"id": j.ID})
		return
	}
	http.Error(w, "Download not found", 400)
}

// A site that refuses Sail with one of these codes may still accept the browser, which has the sign-in.
func browserServerRefused(code int) bool {
	return code == 401 || code == 403 || code == 404 || code == 410
}

// The address the browser started the download from, before redirects. Empty when it is not a browser handoff.
func browserOriginalURL(j *Job) string {
	if j == nil || !strings.HasPrefix(j.RequestID, "browser-") || j.BrowserMetadata == nil || j.IsVideo || j.CredentialID != "" {
		return ""
	}
	o := strings.TrimSpace(j.BrowserMetadata.OriginalURL)
	if o == "" || validateURL(o) != nil {
		return ""
	}
	return o
}

// A handoff that came from the browser: a captured download (browser-) or a link sent for review (link-).
func browserHandoffRequest(j *Job) bool {
	return j != nil && (strings.HasPrefix(j.RequestID, "browser-") || strings.HasPrefix(j.RequestID, "link-")) && !j.IsVideo && j.CredentialID == ""
}

// A link sent for review carries only the address on the page, which is already the original. Both kinds can be handed back.
func browserFallbackEligible(j *Job) bool {
	return browserHandoffRequest(j) && j.Decision != "cancel" && !j.PortablePublicOnly
}

// What the log says about a refused handoff: hosts and paths only, never a query string or a cookie value.
func handoffLogAddr(raw string) string {
	u, e := url.Parse(strings.TrimSpace(raw))
	if e != nil || u.Host == "" {
		return "(none)"
	}
	return u.Scheme + "://" + u.Host + u.Path
}

// A new request to the original address that keeps the range headers of the first one.
func newOriginalRequest(ctx context.Context, first *http.Request, orig, referrer, userAgent string) (*http.Request, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", orig, nil)
	if e != nil {
		return nil, e
	}
	setDownloadReferrer(req, referrer)
	setDownloadUserAgent(req, userAgent)
	for _, h := range []string{"Accept-Encoding", "Range", "If-Range"} {
		if v := first.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	return req, nil
}
