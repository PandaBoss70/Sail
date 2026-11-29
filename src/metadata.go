package main

import (
	"context"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// A job with a saved login is only probed when the caller says the user authorized the login for this check
// (the review window's explicit button). Otherwise no request is made and the size stays unknown.
func (a *App) metadata(w http.ResponseWriter, r *http.Request, id string, loginAuthorized ...bool) {
	a.mu.Lock()
	var raw, referrer, userAgent string
	var proxy DownloadProxy
	publicOnly := false
	credentialID := ""
	var hint *BrowserMetadata
	jobName := ""
	for _, j := range a.state.Jobs {
		if j.ID == id {
			credentialID = j.CredentialID
			hint = j.BrowserMetadata
			jobName = j.Name
			raw = j.URL
			referrer = j.Referrer
			userAgent = j.UserAgent
			proxy = j.Proxy
			publicOnly = j.PortablePublicOnly
			break
		}
	}
	a.mu.Unlock()
	if raw == "" {
		http.Error(w, "Download not found", 400)
		return
	}
	if credentialID != "" && !(len(loginAuthorized) > 0 && loginAuthorized[0]) {
		jsonOut(w, map[string]interface{}{"size": -1, "type": "File", "loginPending": true})
		return
	}
	if hint != nil && hint.TotalBytes >= 0 && credentialID == "" {
		// The browser already reported the size, so no request is needed and the review opens without waiting.
		size, kind := mergeBrowserMetadata(hint.TotalBytes, "", hint, jobName)
		jsonOut(w, map[string]interface{}{"size": size, "type": kind})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "HEAD", raw, nil)
	if e != nil {
		http.Error(w, "Metadata unavailable", 400)
		return
	}
	setDownloadReferrer(req, referrer)
	setDownloadUserAgent(req, userAgent)
	req.Header.Set("Accept-Encoding", "identity")
	client := a.transferClientFor(proxy)
	if publicOnly {
		client = portablePlanClient()
	}
	if credentialID != "" && !publicOnly {
		client = a.credentialedDownloadClient(client, credentialID)
	}
	defer client.CloseIdleConnections()
	res, e := client.Do(req)
	size, kind := int64(-1), ""
	disp := ""
	if e == nil {
		size, kind, disp = readProbe(res, false)
		res.Body.Close()
	}
	if size < 0 || kind == "" || kind == "File" {
		// Some servers refuse HEAD or omit the length. Ask for the first byte only; Content-Range carries the total.
		rq, e2 := http.NewRequestWithContext(ctx, "GET", raw, nil)
		if e2 == nil {
			setDownloadReferrer(rq, referrer)
			setDownloadUserAgent(rq, userAgent)
			rq.Header.Set("Accept-Encoding", "identity")
			rq.Header.Set("Range", "bytes=0-0")
			if r2, e3 := client.Do(rq); e3 == nil {
				s2, k2, d2 := readProbe(r2, true)
				r2.Body.Close()
				if size < 0 {
					size = s2
				}
				if kind == "" || kind == "File" {
					kind = k2
				}
				if disp == "" {
					disp = d2
				}
			}
		}
	}
	size, kind = mergeBrowserMetadata(size, kind, hint, firstNonEmpty(disp, jobName))
	out := map[string]interface{}{"size": size, "type": kind}
	// The server's own name (Content-Disposition), or the type's extension for a name that has none, is offered to
	// the review window, which applies it only while the user has not typed a name.
	if suggested := safeName(firstNonEmpty(disp, "")); disp != "" && suggested != safeName(jobName) {
		out["name"] = suggested
	} else if withExt := nameWithMIMEExtension(jobName, kind); withExt != "" {
		out["name"] = withExt
	}
	jsonOut(w, out)
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// readProbe returns the declared size, the media type and any Content-Disposition file name from one response.
func readProbe(res *http.Response, ranged bool) (int64, string, string) {
	size := res.ContentLength
	if res.StatusCode == 206 || ranged {
		size = -1
		if cr := res.Header.Get("Content-Range"); res.StatusCode == 206 && strings.Contains(cr, "/") {
			if n, err := strconv.ParseInt(strings.TrimSpace(cr[strings.LastIndex(cr, "/")+1:]), 10, 64); err == nil && n >= 0 {
				size = n
			}
		} else if res.StatusCode == 200 && res.ContentLength >= 0 {
			size = res.ContentLength
		}
	} else if res.StatusCode < 200 || res.StatusCode >= 300 {
		size = -1
	}
	kind := strings.TrimSpace(strings.Split(res.Header.Get("Content-Type"), ";")[0])
	lk := strings.ToLower(kind)
	if strings.Contains(lk, "text/html") || strings.Contains(lk, "application/xhtml") {
		size = -1
		kind = ""
	}
	if res.StatusCode >= 400 {
		kind = ""
	}
	return size, kind, dispositionName(res.Header.Get("Content-Disposition"))
}

func dispositionName(h string) string {
	n := parseDispositionName(h)
	if n == "" {
		return ""
	}
	return filepath.Base(strings.ReplaceAll(n, "\\", "/"))
}

// The server answer wins for size when it has one. The browser's own report fills a gap. For the type, a generic
// answer (plain text, octet stream, nothing) yields to the browser's specific type, then to the file extension.
func mergeBrowserMetadata(size int64, kind string, hint *BrowserMetadata, name string) (int64, string) {
	if size < 0 && hint != nil && hint.TotalBytes >= 0 {
		size = hint.TotalBytes
	}
	generic := func(k string) bool {
		k = strings.ToLower(k)
		return k == "" || k == "file" || k == "text/plain" || k == "application/octet-stream" || k == "binary/octet-stream" || k == "application/force-download"
	}
	if generic(kind) && hint != nil && !generic(hint.MIME) {
		kind = hint.MIME
	}
	if generic(kind) {
		if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); t != "" {
			kind = strings.Split(t, ";")[0]
		}
	}
	if kind == "" {
		if hint != nil && hint.MIME != "" {
			kind = hint.MIME
		} else {
			kind = "File"
		}
	}
	return size, kind
}

type ConnectionInfo struct {
	Index                          int
	Start, End, Done, Total, Speed int64
	Status                         string
}

func (a *App) connectionState(j *Job, i int, status string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if i < len(j.Segments) {
		j.Segments[i].Status = status
	}
}
func (a *App) connectionBytes(j *Job, i int, n int64) {
	if i < len(j.Segments) {
		j.Segments[i].Done += n
	}
}
func humanHTTP(status int) string {
	if status == 407 {
		return errProxyLoginRefused.Error()
	}
	return "Server returned HTTP " + strconv.Itoa(status)
}
