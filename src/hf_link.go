package main

import (
	"net/url"
	"strings"
)

// huggingFaceFileLink turns the address of a file's page on Hugging Face
// (owner/name/blob/revision/path, or datasets/owner/name/blob/...) into the
// address of the file itself (.../resolve/...), which is what can be
// downloaded. Any other address is returned unchanged.
func huggingFaceFileLink(raw string) (string, bool) {
	u, e := url.Parse(strings.TrimSpace(raw))
	if e != nil || u.Scheme != "https" || u.User != nil {
		return raw, false
	}
	if h := strings.ToLower(u.Hostname()); h != "huggingface.co" && h != "hf-mirror.com" {
		return raw, false
	}
	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	i := 0
	if len(parts) > 0 && parts[0] == "datasets" {
		i = 1
	}
	if len(parts) < i+5 || parts[i+2] != "blob" {
		return raw, false
	}
	for _, p := range parts[i : i+2] {
		if p == "" || p == "." || p == ".." || strings.Contains(p, "%") {
			return raw, false
		}
	}
	for _, p := range parts[i+3:] {
		if p == "" || p == "." || p == ".." {
			return raw, false
		}
	}
	parts[i+2] = "resolve"
	u.Path = ""
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	u.RawPath = "/" + strings.Join(parts, "/")
	if p, e := url.PathUnescape(u.RawPath); e == nil {
		u.Path = p
	}
	return u.String(), true
}
