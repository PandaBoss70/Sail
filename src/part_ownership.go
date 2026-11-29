package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
)

// PartCheckpoint records what the single-stream part held at the last checkpoint: its size and SHA-256, bound to the
// representation (validators) the bytes came from. A later attempt continues the part only if the file it opens matches.
type PartCheckpoint struct {
	Name     string
	Size     int64
	SHA256   string
	ETag     string
	Modified string
	URL      string
	Bind     string // see requestBind
}

// adoptOrdinaryPart decides, on the handle-bound route, what to do with the file at the part name before any request.
// Proof needs a strong ETag (a weak one or a modification time alone proves nothing), the same exact URL, the same name,
// and a regular file (opened without following links) whose bytes hash to the checkpoint.
//   - Exactly Size bytes and matching: adopted and continued through that handle.
//   - Longer than Size: the tail is nobody's proven data. The file is never touched. The first Size bytes are read once from
//     the handle, hashed while they are copied into a fresh exclusive stage, and the stage is used only if that hash equals
//     the checkpoint; the original is listed in Leftovers.
//   - Anything else (no proof, other bytes, a link, another resource): the file stays as it is, is listed, and the job moves
//     to a fresh exclusive stage without resume.
func (a *App) adoptOrdinaryPart(ctx context.Context, j *Job, part, etag, modified string) (f *os.File, sum hash.Hash, size int64, switched bool, err error) {
	if _, e := os.Lstat(part); errors.Is(e, os.ErrNotExist) {
		return nil, nil, 0, false, nil
	}
	a.mu.Lock()
	cp := j.PartState
	url := j.URL
	a.mu.Unlock()
	h, e := openPartForPublish(part, os.O_RDWR)
	proof := e == nil && cp != nil && cp.Name == part && etag != "" && cp.ETag == etag && cp.URL == url && cp.Size > 0 && cp.Bind != ""
	if proof {
		bind, probedETag, pe := a.probeBind(ctx, j)
		if pe != nil { // cannot judge now: keep everything exactly as it is and let the caller retry
			h.Close()
			return nil, nil, 0, false, pe
		}
		proof = bind == cp.Bind && probedETag == cp.ETag
	}
	if proof {
		st, se := h.Stat()
		switch {
		case se != nil || st.Size() < cp.Size:
		case st.Size() == cp.Size:
			hs := sha256.New()
			n, he := io.Copy(hs, &contextFileReader{ctx: ctx, r: io.NewSectionReader(h, 0, cp.Size)})
			if he != nil && ctx.Err() != nil {
				h.Close()
				return nil, nil, 0, false, ctx.Err()
			}
			if he == nil && n == cp.Size && fmt.Sprintf("%x", hs.Sum(nil)) == cp.SHA256 {
				if _, se := h.Seek(cp.Size, io.SeekStart); se == nil {
					return h, hs, cp.Size, false, nil
				}
			}
		default: // longer: keep the original untouched, continue from a verified copy of the prefix
			a.mu.Lock()
			oldSalt := j.StageSalt
			j.StageSalt = "-" + randomID(16)
			_, newPart := a.paths(j)
			a.mu.Unlock()
			ns, ne := openExclusiveStage(filepath.Dir(newPart), filepath.Base(newPart))
			if ne == nil {
				hs := sha256.New()
				n, ce := io.Copy(io.MultiWriter(ns, hs), &contextFileReader{ctx: ctx, r: io.NewSectionReader(h, 0, cp.Size)})
				if ce == nil && n == cp.Size && fmt.Sprintf("%x", hs.Sum(nil)) == cp.SHA256 && ns.Sync() == nil {
					a.mu.Lock()
					oldLeft, oldState := j.Leftovers, j.PartState
					j.Leftovers = appendUnique(append([]string(nil), j.Leftovers...), part)
					j.PartState = &PartCheckpoint{Name: newPart, Size: cp.Size, SHA256: cp.SHA256, ETag: cp.ETag, Modified: cp.Modified, URL: cp.URL, Bind: cp.Bind}
					se := a.save()
					if se != nil { // nothing may point at the new stage: put every field back
						j.Leftovers, j.PartState, j.StageSalt = oldLeft, oldState, oldSalt
					}
					a.mu.Unlock()
					h.Close()
					if se == nil {
						return ns, hs, cp.Size, true, nil
					}
					ns.Truncate(0) // the stage is ours: emptied through its handle; its empty name stays (never removed by name)
					ns.Close()
					return nil, nil, 0, false, se
				}
				ns.Truncate(0) // our own stage, through its own handle
				ns.Close()
				if ctx.Err() != nil {
					h.Close()
					a.mu.Lock()
					j.StageSalt = oldSalt
					a.mu.Unlock()
					return nil, nil, 0, false, ctx.Err()
				}
			}
			a.mu.Lock()
			j.StageSalt = oldSalt
			a.mu.Unlock()
		}
	}
	if h != nil {
		h.Close()
	}
	// Not ours (or not provable): keep it as it is and start a fresh independent stage.
	a.mu.Lock()
	old := *j
	j.Leftovers = appendUnique(j.Leftovers, part)
	j.PartState = nil
	j.LoginRetryGuard = true
	j.StageSalt = "-" + randomID(16)
	j.ETag, j.Modified, j.Done, j.Total, j.Segments = "", "", 0, -1, nil
	if se := a.save(); se != nil {
		*j = old
		a.mu.Unlock()
		return nil, nil, 0, false, se
	}
	a.mu.Unlock()
	return nil, nil, 0, true, nil
}

// recordPart stores the checkpoint for what this attempt has written through its own handle. The caller syncs first.
func (a *App) recordPart(j *Job, part string, sum hash.Hash, size int64, bind string) {
	if sum == nil || size <= 0 {
		return
	}
	a.mu.Lock()
	j.PartState = &PartCheckpoint{Name: part, Size: size, SHA256: fmt.Sprintf("%x", sum.Sum(nil)), ETag: j.ETag, Modified: j.Modified, URL: j.URL, Bind: bind}
	a.mu.Unlock()
}

// requestBind is the identity of what a checkpoint's bytes were fetched from: the effective resource after redirects
// (the exact address including its query) and the request context
// (credential reference, referrer, user agent, proxy mode and addresses without any user-info). Only a SHA-256 digest is
// stored; no credential value or proxy password is ever part of it. The caller holds no lock.
func (a *App) requestBind(j *Job, eff *url.URL) string {
	a.mu.Lock()
	cred, ref, ua, px := j.CredentialID, j.Referrer, j.UserAgent, j.Proxy
	a.mu.Unlock()
	strip := func(s string) string {
		if s == "" {
			return ""
		}
		u, e := url.Parse(s)
		if e != nil {
			return "unparsable"
		}
		u.User = nil
		return u.String()
	}
	h := sha256.New()
	// The effective resource is the exact address including its query: a query can name entirely different content, and a
	// restart that keeps the old bytes is better than mixed bytes. Signed links that change per request therefore restart.
	credFP := ""
	if cred != "" {
		credFP = a.credentialStore().Fingerprint(cred)
	}
	for _, part := range []string{"sail-bind-v2", eff.Scheme + "://" + eff.Host + eff.EscapedPath() + "?" + eff.RawQuery, cred, credFP, ref, ua, px.Mode, strip(px.URL), strip(px.HTTPSURL), px.NoProxy} {
		io.WriteString(h, part)
		h.Write([]byte{0})
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// probeBind asks for one byte with the same client, credentials and headers a transfer would use and returns the bind of
// the effective resource plus the validator that answered. A failed probe is an error, never a reason to drop data.
func (a *App) probeBind(ctx context.Context, j *Job) (bind, etag string, err error) {
	a.mu.Lock()
	target, referrer, userAgent, proxy := j.URL, j.Referrer, j.UserAgent, j.Proxy
	a.mu.Unlock()
	req, e := http.NewRequestWithContext(ctx, "GET", target, nil)
	if e != nil {
		return "", "", e
	}
	setDownloadReferrer(req, referrer)
	setDownloadUserAgent(req, userAgent)
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Range", "bytes=0-0")
	client := a.downloadClientForProxy(proxy, j)
	defer client.CloseIdleConnections()
	resp, e := client.Do(req)
	if e != nil {
		return "", "", transferErrorFor(j, e)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 407 {
		return "", "", errProxyLoginRefused
	}
	if resp.StatusCode != 200 && resp.StatusCode != 206 {
		return "", "", errors.New("The partial download could not be checked against the server yet. Nothing was changed; try again.")
	}
	return a.requestBind(j, resp.Request.URL), resp.Header.Get("ETag"), nil
}

// saveCheckpoint saves the state once and tells the truth when that fails: the warning is cleared before the single save
// (so a successful save leaves no stale warning on disk) and set again in memory if the save fails. The caller holds a.mu.
func (a *App) saveCheckpoint(j *Job) error {
	prev := j.ResumeWarning
	j.ResumeWarning = ""
	e := a.save()
	if e != nil {
		j.ResumeWarning = "Progress could not be saved. If Sail is closed now, this download may start again."
	}
	_ = prev
	return e
}
