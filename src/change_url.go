package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Change address and mirrors. A new address (or a mirror of the same file) is accepted for a download only after one
// ranged request shows the same file: the same total size and, when the download recorded a strong ETag, the same ETag.
// Anything else is refused and the download is left exactly as it was.
const maxMirrors = 5

var errAddressNotSame = errors.New("That address does not serve the same file as this download (the size or version differs), so it was not used")

// addressIdentity asks for one byte of target with the download's own client, headers and proxy and returns the total
// size and ETag the server reports. The caller must not hold a.mu.
func (a *App) addressIdentity(ctx context.Context, j *Job, target string) (total int64, etag string, err error) {
	a.mu.Lock()
	referrer, userAgent, proxy := j.Referrer, j.UserAgent, j.Proxy
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "GET", target, nil)
	if e != nil {
		return 0, "", e
	}
	setDownloadReferrer(req, referrer)
	setDownloadUserAgent(req, userAgent)
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Range", "bytes=0-0")
	client := a.downloadClientForProxy(proxy, j)
	defer client.CloseIdleConnections()
	resp, e := client.Do(req)
	if e != nil {
		return 0, "", transferErrorFor(j, e)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 206:
		var s, en, t int64
		if _, e := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &s, &en, &t); e != nil || t < 1 {
			return 0, "", errors.New("The server did not report the size of the file")
		}
		total = t
	case 200:
		total = resp.ContentLength
		if total < 1 {
			if n, e := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64); e == nil {
				total = n
			}
		}
		if total < 1 {
			return 0, "", errors.New("The server did not report the size of the file")
		}
	default:
		return 0, "", errors.New("The server answered with status " + strconv.Itoa(resp.StatusCode))
	}
	etag = resp.Header.Get("ETag")
	if strings.HasPrefix(etag, "W/") {
		etag = ""
	}
	return total, etag, nil
}

// sameFile decides, from what the job recorded, whether the answering address serves the same file.
func sameFile(j *Job, total int64, etag string) error {
	if j.Total > 0 && total != j.Total {
		return errAddressNotSame
	}
	if j.Total <= 0 && j.Done > 0 {
		return errAddressNotSame
	}
	if j.ETag != "" && etag != j.ETag {
		return errAddressNotSame
	}
	return nil
}

func cleanMirrorList(list []string, primary string) ([]string, error) {
	var out []string
	seen := map[string]bool{primary: true}
	for _, m := range list {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		if e := validateURL(m); e != nil {
			return nil, e
		}
		seen[m] = true
		out = append(out, m)
	}
	if len(out) > maxMirrors {
		return nil, errors.New("At most " + strconv.Itoa(maxMirrors) + " mirrors can be added")
	}
	return out, nil
}

// saveMirrors replaces the mirror list of a download. Mirrors are only checked when they are needed.
func (a *App) saveMirrors(id string, list []string) error {
	for _, j := range a.state.Jobs {
		if j.ID != id {
			continue
		}
		if j.IsVideo || j.PortablePublicOnly {
			return errors.New("This download cannot have mirrors")
		}
		clean, e := cleanMirrorList(list, j.URL)
		if e != nil {
			return e
		}
		old := j.Mirrors
		j.Mirrors = clean
		if e := a.save(); e != nil {
			j.Mirrors = old
			return e
		}
		return nil
	}
	return errors.New("download not found")
}

// tryMirrors runs after a download failed. It checks each mirror in order and, for the first one that proves to be the
// same file, switches the download to it and queues it again. Caller does not hold a.mu.
func (a *App) tryMirrors(jobID string) {
	a.mu.Lock()
	var j *Job
	for _, c := range a.state.Jobs {
		if c.ID == jobID {
			j = c
		}
	}
	if j == nil || j.Status != "error" || j.Running || len(j.Mirrors) == 0 {
		a.mu.Unlock()
		return
	}
	list := append([]string{}, j.Mirrors...)
	a.mu.Unlock()
	for _, m := range list {
		total, etag, e := a.addressIdentity(context.Background(), j, m)
		if e != nil {
			sailLogC("DOWNLOAD", "mirror rejected: %v", e)
			continue
		}
		a.mu.Lock()
		if j.Status != "error" || j.Running {
			a.mu.Unlock()
			return
		}
		if e := sameFile(j, total, etag); e != nil {
			a.mu.Unlock()
			sailLogC("DOWNLOAD", "mirror rejected: different size or version")
			continue
		}
		rest := []string{j.URL}
		for _, x := range j.Mirrors {
			if x != m {
				rest = append(rest, x)
			}
		}
		old, oldM := j.URL, j.Mirrors
		j.URL, j.Mirrors, j.Error, j.RetryAt, j.Status = m, rest, "", 0, "queued"
		if e := a.save(); e != nil {
			j.URL, j.Mirrors, j.Status = old, oldM, "error"
			a.mu.Unlock()
			return
		}
		sailLogC("DOWNLOAD", "download: switched to a mirror for %s", j.Name)
		a.startReadyJobs()
		a.mu.Unlock()
		return
	}
}
