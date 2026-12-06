package main

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// File naming for a link. The order is: the server's Content-Disposition name, then the name in the link's own path,
// then the name in the path of the final address after redirects. A name that still has no extension gets one from
// the Content-Type. A link such as https://host/download/windows that redirects to /downloads/App-Setup-1.0-x64.exe
// has no extension and no file name of its own, so the name has to come from the redirect or the headers.

// urlPathName is the last path segment of a link, unescaped, or "" when the path has none.
func urlPathName(u *url.URL) string {
	if u == nil {
		return ""
	}
	p := strings.TrimRight(u.Path, "/")
	if p == "" {
		return ""
	}
	n, err := url.PathUnescape(filepath.Base(filepath.FromSlash(p)))
	if err != nil || n == "." || n == "/" || n == string(filepath.Separator) {
		return ""
	}
	return n
}

// dynamicExt lists extensions of pages that produce a download instead of being the file.
func dynamicExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".php", ".asp", ".aspx", ".jsp", ".cgi", ".do", ".action", ".html", ".htm", ".axd", ".ashx":
		return true
	}
	return false
}

// nameNeedsResolving reports whether a job's name came from the link itself (so it can be corrected from the
// server's answer) and is weak: no extension, or the extension of a page.
func nameNeedsResolving(current, rawURL string, fromBrowser ...bool) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	base := urlPathName(u)
	derived := base == "" && (current == "download.bin" || current == "")
	if base != "" && safeName(base) == current {
		derived = true
	}
	ext := filepath.Ext(current)
	weak := ext == "" || dynamicExt(ext) || current == "download.bin"
	if !derived {
		// Typed by the user: never touched. A name the browser handed over is not the user's own choice, so a
		// weak one may still be corrected from the server's answer.
		return weak && len(fromBrowser) > 0 && fromBrowser[0]
	}
	return weak
}

// resolveDownloadName applies the order above to a current (link-derived) name. It returns the name unchanged when
// the answer carries nothing better.
func resolveDownloadName(current string, final *url.URL, disposition, kind string) string {
	if d := safeName(disposition); disposition != "" && d != "" {
		if filepath.Ext(d) == "" {
			if withExt := nameWithMIMEExtension(d, kind); withExt != "" {
				return withExt
			}
		}
		return d
	}
	name := current
	if name == "download.bin" || name == "" || filepath.Ext(name) == "" || dynamicExt(filepath.Ext(name)) {
		if fp := urlPathName(final); fp != "" {
			if fn := safeName(fp); filepath.Ext(fn) != "" && !dynamicExt(filepath.Ext(fn)) {
				name = fn
			} else if name == "download.bin" || name == "" {
				name = fn
			}
		}
	}
	if name == "" {
		name = "download.bin"
	}
	if filepath.Ext(name) == "" || dynamicExt(filepath.Ext(name)) {
		base := name
		if dynamicExt(filepath.Ext(base)) {
			base = strings.TrimSuffix(base, filepath.Ext(base))
		}
		if withExt := nameWithMIMEExtension(base, kind); withExt != "" {
			return withExt
		}
	}
	return name
}

// refineJobName asks the server what the file is called, once, for a job whose name came from the link and is weak,
// and renames the job before any byte is written. Any failure leaves the name as it was.
func (a *App) refineJobName(ctx context.Context, j *Job) {
	a.mu.Lock()
	cur, raw := j.Name, j.URL
	fromBrowser, browserMIME := false, ""
	if j.BrowserMetadata != nil && j.BrowserMetadata.Name != "" {
		// The browser's own name is what gets resolved, not the extension Sail guessed for it, so the real name
		// in the link is not hidden behind a guess.
		cur, fromBrowser, browserMIME = j.BrowserMetadata.Name, true, j.BrowserMetadata.MIME
	}
	need := !j.IsVideo && j.Dynamic == nil && !j.PortablePublicOnly && j.CredentialID == "" && nameNeedsResolving(cur, raw, fromBrowser)
	referrer, userAgent, proxy := j.Referrer, j.UserAgent, j.Proxy
	a.mu.Unlock()
	if !need {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	client := a.downloadClientForProxy(proxy, j)
	defer client.CloseIdleConnections()
	var final *url.URL
	disp, kind := "", ""
	for _, ranged := range []bool{false, true} {
		method := "HEAD"
		if ranged {
			method = "GET"
		}
		req, e := http.NewRequestWithContext(ctx, method, raw, nil)
		if e != nil {
			return
		}
		setDownloadReferrer(req, referrer)
		setDownloadUserAgent(req, userAgent)
		req.Header.Set("Accept-Encoding", "identity")
		if ranged {
			req.Header.Set("Range", "bytes=0-0")
		}
		res, e := client.Do(req)
		if e != nil {
			continue
		}
		res.Body.Close()
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			if res.Request != nil {
				final = res.Request.URL
			}
			disp = dispositionName(res.Header.Get("Content-Disposition"))
			kind = strings.TrimSpace(strings.Split(res.Header.Get("Content-Type"), ";")[0])
			if lk := strings.ToLower(kind); strings.Contains(lk, "text/html") {
				kind = ""
			}
			break
		}
	}
	if final == nil {
		return
	}
	if kind == "" {
		kind = browserMIME
	}
	name := resolveDownloadName(cur, final, disp, kind)
	if name == "" || name == cur {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// The name is corrected while the job is still being reviewed (pending) or right before its first byte is
	// written; once it is running under another name the answer is too late.
	if j.Name != cur && !fromBrowser {
		return
	}
	if !j.Running && j.Status != "pending" {
		return
	}
	folder := a.jobFolder(j)
	ext := filepath.Ext(name)
	if l := strings.ToLower(name); ext != "" && strings.HasSuffix(strings.TrimSuffix(l, strings.ToLower(ext)), ".tar") {
		ext = ".tar" + ext
	}
	stem := strings.TrimSuffix(name, ext)
	free := func(n string) bool {
		p := filepath.Join(folder, n)
		if _, e := os.Stat(p); e == nil {
			return false
		}
		for _, o := range a.state.Jobs {
			if o != j && (strings.EqualFold(o.Name, n) && a.jobFolder(o) == folder) {
				return false
			}
		}
		return true
	}
	cand := name
	for n := 2; !free(cand) && n < 10000; n++ {
		cand = stem + " (" + itoa(n) + ")" + ext
	}
	if !free(cand) {
		return
	}
	sailLogC("DOWNLOAD", "download: file name %q taken from the server's answer instead of the link (%q)", cand, cur)
	j.Name = cand
	a.save()
}
