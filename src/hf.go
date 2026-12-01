package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Hugging Face repository window (opt-in, off by default). Lists the files of a public model or dataset with their sizes
// and SHA-256, so the user can pick files that are then added as ordinary downloads and checked against the SHA-256 when
// they finish. Only huggingface.co is contacted. No account, token or login is used: private and gated repositories are
// reported as unavailable.
const (
	hfHost        = "huggingface.co"
	hfMaxListBody = 16 << 20
	hfMaxFiles    = 2000
)

type hfRepo struct {
	Kind string `json:"kind"` // models or datasets
	ID   string `json:"id"`
	Rev  string `json:"rev"`
}

type hfFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
	URL    string `json:"url"`
}

var errHFUnavailable = errors.New("This repository is private, gated or does not exist. Sail does not use Hugging Face accounts")

func hfValidPart(s string) bool {
	if s == "" || len(s) > 96 || strings.HasPrefix(s, ".") || strings.HasPrefix(s, "-") || strings.Contains(s, "..") {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// parseHFRepo accepts owner/name, datasets/owner/name or a huggingface.co address of a repository page (or a folder in it).
func parseHFRepo(in string) (hfRepo, error) {
	in = strings.TrimSpace(in)
	r := hfRepo{Kind: "models", Rev: "main"}
	path := in
	if strings.Contains(in, "://") {
		u, e := url.Parse(in)
		if e != nil || u.Scheme != "https" || u.User != nil || !strings.EqualFold(u.Hostname(), hfHost) {
			return r, errors.New("Enter owner/name or a huggingface.co link")
		}
		path = u.Path
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) > 0 && parts[0] == "datasets" {
		r.Kind = "datasets"
		parts = parts[1:]
	}
	if len(parts) < 2 || !hfValidPart(parts[0]) || !hfValidPart(parts[1]) {
		return r, errors.New("Enter owner/name or a huggingface.co link")
	}
	r.ID = parts[0] + "/" + parts[1]
	if len(parts) >= 4 && (parts[2] == "tree" || parts[2] == "blob" || parts[2] == "resolve") && hfValidPart(parts[3]) {
		r.Rev = parts[3]
	}
	return r, nil
}

func hfFileURL(r hfRepo, p string) string {
	prefix := ""
	if r.Kind == "datasets" {
		prefix = "datasets/"
	}
	segs := strings.Split(p, "/")
	for i := range segs {
		segs[i] = url.PathEscape(segs[i])
	}
	return "https://" + hfHost + "/" + prefix + r.ID + "/resolve/" + url.PathEscape(r.Rev) + "/" + strings.Join(segs, "/")
}

type hfTreeEntry struct {
	Type string `json:"type"`
	Path string `json:"path"`
	Size int64  `json:"size"`
	LFS  *struct {
		OID string `json:"oid"`
	} `json:"lfs"`
}

func parseHFTree(r hfRepo, body []byte) ([]hfFile, error) {
	var entries []hfTreeEntry
	if e := json.Unmarshal(body, &entries); e != nil {
		return nil, errors.New("Hugging Face returned an answer Sail could not read")
	}
	var out []hfFile
	for _, en := range entries {
		if en.Type != "file" || en.Path == "" || strings.Contains(en.Path, "..") || strings.HasPrefix(en.Path, "/") {
			continue
		}
		f := hfFile{Path: en.Path, Size: en.Size, URL: hfFileURL(r, en.Path)}
		if en.LFS != nil && len(en.LFS.OID) == 64 {
			f.SHA256 = strings.ToLower(en.LFS.OID)
		}
		out = append(out, f)
		if len(out) >= hfMaxFiles {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func (a *App) hfList(ctx context.Context, input string) (hfRepo, []hfFile, error) {
	r, e := parseHFRepo(input)
	if e != nil {
		return r, nil, e
	}
	api := "https://" + hfHost + "/api/" + r.Kind + "/" + r.ID + "/tree/" + url.PathEscape(r.Rev) + "?recursive=true"
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "GET", api, nil)
	if e != nil {
		return r, nil, e
	}
	req.Header.Set("Accept", "application/json")
	client := a.downloadClientForProxy(a.state.DownloadProxy, nil)
	defer client.CloseIdleConnections()
	prev := client.CheckRedirect
	client.CheckRedirect = func(rq *http.Request, via []*http.Request) error {
		if rq.URL.Scheme != "https" || !strings.EqualFold(rq.URL.Hostname(), hfHost) || len(via) > 3 {
			return errors.New("redirect refused")
		}
		if prev != nil {
			return prev(rq, via)
		}
		return nil
	}
	resp, e := client.Do(req)
	if e != nil {
		return r, nil, errors.New("Hugging Face could not be reached")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 {
		return r, nil, errHFUnavailable
	}
	if resp.StatusCode != 200 {
		return r, nil, errors.New("Hugging Face answered with status " + itoa(resp.StatusCode))
	}
	body, e := io.ReadAll(io.LimitReader(resp.Body, hfMaxListBody))
	if e != nil {
		return r, nil, errors.New("Hugging Face could not be reached")
	}
	files, e := parseHFTree(r, body)
	return r, files, e
}

// verifyExpectedHash checks a finished file against the SHA-256 given when it was added. Caller does not hold a.mu.
func (a *App) verifyExpectedHash(id, path, expected string) {
	verdict := "error"
	if res, e := checkFileHash(path, expected); e == nil {
		if res.Match {
			verdict = "match"
		} else {
			verdict = "mismatch"
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, j := range a.state.Jobs {
		if j.ID == id {
			j.HashVerdict = verdict
		}
	}
	a.save()
	sailLogC("DOWNLOAD", "integrity check: %s", verdict)
}

func (a *App) saveHFSettings(on bool) error {
	old := a.state.HFEnabled
	a.state.HFEnabled = on
	if e := a.save(); e != nil {
		a.state.HFEnabled = old
		return e
	}
	return nil
}
