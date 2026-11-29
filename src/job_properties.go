package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Caller holds a.mu. Properties do not silently move files or start work.
func (a *App) setJobProperties(id, description, referrer string) error {
	if e := validateDownloadDescription(description); e != nil {
		return e
	}
	referrer = strings.TrimSpace(referrer)
	if referrer != "" {
		if e := validateURL(referrer); e != nil {
			return errors.New("Invalid referring page URL")
		}
	}
	for _, j := range a.state.Jobs {
		if j.ID == id {
			oldD, oldR := j.Description, j.Referrer
			j.Description = description
			j.Referrer = referrer
			if e := a.save(); e != nil {
				j.Description = oldD
				j.Referrer = oldR
				return e
			}
			return nil
		}
	}
	return errors.New("Download not found")
}

// The old partial data is never destroyed by link refresh. A retained strong
// validator and exact resource size must match before accepting a replacement.
func (a *App) replaceDownloadAddress(ctx context.Context, id, raw string) (result error) {
	raw = strings.TrimSpace(raw)
	if e := validateURL(raw); e != nil {
		return e
	}
	a.mu.Lock()
	var job *Job
	for _, j := range a.state.Jobs {
		if j.ID == id {
			job = j
			break
		}
	}
	if job == nil {
		a.mu.Unlock()
		return errors.New("Download not found")
	}
	if job.Running || job.IsVideo || (job.Status != "paused" && job.Status != "error") {
		a.mu.Unlock()
		return errors.New("Pause the direct-file download before replacing its address")
	}
	referrer := job.Referrer
	userAgent := job.UserAgent
	proxy := job.Proxy
	publicOnly := job.PortablePublicOnly
	if publicOnly {
		if !validPortablePlanTarget(raw) {
			a.mu.Unlock()
			return errors.New("Imported plan address change failed; review source and public-network policy")
		}
		for _, other := range a.state.Jobs {
			if other != job && other.Status != "canceled" && ValidateSailListURL(other.URL) == nil && portablePlanURLKey(other.URL) == portablePlanURLKey(raw) {
				a.mu.Unlock()
				return errors.New("Imported plan address change failed; review source and public-network policy")
			}
		}
	}
	if publicOnly {
		defer func() {
			if result != nil {
				result = errors.New("Imported plan address change failed; review source and public-network policy")
			}
		}()
	}
	originalStatus := job.Status
	oldURL, etag, total, done, segmentCount := job.URL, job.ETag, job.Total, job.Done, job.SegmentCount
	_, part := a.paths(job)
	type retainedPart struct {
		path        string
		start, size int64
	}
	var retained []retainedPart
	inspect := func(path string, start int64) error {
		st, e := os.Stat(path)
		if os.IsNotExist(e) {
			return nil
		}
		if e != nil {
			return e
		}
		if !st.Mode().IsRegular() {
			return errors.New("Partial path is not a regular file")
		}
		if st.Size() > 0 {
			retained = append(retained, retainedPart{path, start, st.Size()})
		}
		return nil
	}
	if e := inspect(part, 0); e != nil {
		a.mu.Unlock()
		return e
	}
	if segmentCount < 0 || segmentCount > 32 {
		a.mu.Unlock()
		return errors.New("Invalid saved segment layout")
	}
	for i := 0; i < segmentCount; i++ {
		if e := inspect(part+".segment-"+strconv.Itoa(i), int64(i)*total/int64(segmentCount)); e != nil {
			a.mu.Unlock()
			return e
		}
	}
	if done > 0 && len(retained) == 0 {
		a.mu.Unlock()
		return errors.New("Saved progress has no partial files. Keep this entry and create a new download instead")
	}
	hasPartial := len(retained) > 0

	if hasPartial && (etag == "" || strings.HasPrefix(etag, "W/") || total <= 0) {
		a.mu.Unlock()
		return errors.New("Cannot safely match this partial file without a strong validator and known size. Keep it and create a new download instead")
	}
	a.mu.Unlock()
	if hasPartial {
		check, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		req, e := http.NewRequestWithContext(check, "HEAD", raw, nil)
		if e != nil {
			return e
		}
		setDownloadReferrer(req, referrer)
		setDownloadUserAgent(req, userAgent)
		req.Header.Set("Accept-Encoding", "identity")
		req.Header.Set("If-Match", etag)
		client := a.transferClientFor(proxy)
		if publicOnly {
			client = portablePlanClient()
		}
		defer client.CloseIdleConnections()
		res, e := client.Do(req)
		if e != nil {
			return proxyRefusalError(e)
		}
		res.Body.Close()
		if res.StatusCode == 407 {
			return errProxyLoginRefused
		}
		if res.StatusCode != http.StatusOK || res.Header.Get("ETag") != etag || res.ContentLength != total {
			return errors.New("Replacement link does not verify as the same file. Existing partial files were kept")
		}
		// ETags are scoped to resources, not globally unique IDs. Verify every
		// retained byte against the replacement rather than trusting a matching label.
		for _, p := range retained {
			if p.start < 0 || p.size > total-p.start {
				return errors.New("Invalid saved partial range")
			}
			req, e := http.NewRequestWithContext(check, "GET", raw, nil)
			if e != nil {
				return e
			}
			setDownloadReferrer(req, referrer)
			setDownloadUserAgent(req, userAgent)
			req.Header.Set("Accept-Encoding", "identity")
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", p.start, p.start+p.size-1))
			req.Header.Set("If-Match", etag)
			resp, e := client.Do(req)
			if e != nil {
				return proxyRefusalError(e)
			}
			if resp.StatusCode == 407 {
				resp.Body.Close()
				return errProxyLoginRefused
			}
			expected := fmt.Sprintf("bytes %d-%d/%d", p.start, p.start+p.size-1, total)
			if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("ETag") != etag || resp.Header.Get("Content-Range") != expected || resp.ContentLength != p.size {
				resp.Body.Close()
				return errors.New("Replacement server did not verify the saved byte range")
			}
			f, e := os.Open(p.path)
			if e != nil {
				resp.Body.Close()
				return e
			}
			left := p.size
			local, remote := make([]byte, 32768), make([]byte, 32768)
			for left > 0 {
				n := int64(len(local))
				if left < n {
					n = left
				}
				_, e1 := io.ReadFull(f, local[:n])
				_, e2 := io.ReadFull(resp.Body, remote[:n])
				if e1 != nil || e2 != nil || !bytes.Equal(local[:n], remote[:n]) {
					f.Close()
					resp.Body.Close()
					return errors.New("Replacement bytes differ from the saved partial file. Existing files were kept")
				}
				left -= n
			}
			f.Close()
			var one [1]byte
			n, e := resp.Body.Read(one[:])
			resp.Body.Close()
			if n != 0 || e != io.EOF {
				return errors.New("Replacement range had unexpected extra bytes")
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if job.Running || job.URL != oldURL || job.ETag != etag || job.Total != total || job.Done != done || job.SegmentCount != segmentCount || job.Status != originalStatus || job.Status == "complete" || job.Status == "canceled" {
		return errors.New("Download changed while checking the replacement link. Try again")
	}
	present := false
	for _, j := range a.state.Jobs {
		if j == job {
			present = true
			break
		}
	}
	if !present {
		return errors.New("Download no longer exists")
	}
	if publicOnly {
		for _, other := range a.state.Jobs {
			if other != job && other.Status != "canceled" && ValidateSailListURL(other.URL) == nil && portablePlanURLKey(other.URL) == portablePlanURLKey(raw) {
				return errors.New("Imported plan address change failed; review source and public-network policy")
			}
		}
	}
	oldStatus, oldError := job.Status, job.Error
	oldVT := [4]string{job.VTChoice, job.VTBoundURL, job.VTState, job.VTDetail}
	job.URL = raw
	job.VTChoice, job.VTBoundURL, job.VTState, job.VTDetail = "", "", "", ""
	job.Status = "paused"
	job.Error = ""
	if e := a.save(); e != nil {
		job.URL = oldURL
		job.Status = oldStatus
		job.Error = oldError
		job.VTChoice, job.VTBoundURL, job.VTState, job.VTDetail = oldVT[0], oldVT[1], oldVT[2], oldVT[3]
		return e
	}
	return nil
}

func validateDownloadDescription(description string) error {
	if len(description) > 4096 {
		return errors.New("Description must be at most 4096 UTF-8 bytes.")
	}
	if !utf8.ValidString(description) || strings.ContainsRune(description, 0) {
		return errors.New("Invalid download description")
	}
	return nil
}
