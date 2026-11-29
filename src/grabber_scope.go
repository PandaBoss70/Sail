package main

import (
	"errors"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Pure initial explorer policy, no requests or admission into download queues.
// Query URLs are not eligible in this first boundary, avoiding incidental
// secret duplication. Exact origin deliberately excludes subdomain expansion.
type sailGrabberScope struct {
	Start, Origin, Directory string
	Depth, Pages, Candidates int
}

func canonicalGrabberURL(raw string) (*url.URL, error) {
	bad := errors.New("Grabber requires an unambiguous HTTP(S) URL without query data")
	if len(raw) > 4096 || strings.ContainsAny(raw, "\x00\r\n\\") || strings.TrimSpace(raw) != raw {
		return nil, bad
	}
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || u.Opaque != "" || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.ForceQuery {
		return nil, bad
	}
	host := strings.ToLower(u.Hostname())
	if net.ParseIP(host) == nil {
		last := host[strings.LastIndex(host, ".")+1:]
		numeric := true
		for _, r := range last {
			if r < '0' || r > '9' {
				numeric = false
			}
		}
		if numeric || strings.HasPrefix(last, "0x") {
			return nil, bad
		}
		if len(host) > 253 {
			return nil, bad
		}
		for _, label := range strings.Split(host, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return nil, bad
			}
			for _, r := range label {
				if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
					return nil, bad
				}
			}
		}
	}
	for _, r := range host {
		if r <= 32 || r >= 127 || strings.ContainsRune("%/\\@?#", r) {
			return nil, bad
		}
	}
	if strings.HasSuffix(host, ".") {
		return nil, bad
	}
	port := u.Port()
	if port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 {
			return nil, bad
		}
		port = strconv.Itoa(n)
	}
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		if net.ParseIP(host) == nil {
			last := host[strings.LastIndex(host, ".")+1:]
			numeric := true
			for _, r := range last {
				if r < '0' || r > '9' {
					numeric = false
				}
			}
			if numeric || strings.HasPrefix(last, "0x") {
				return nil, bad
			}
			return nil, bad
		}
		host = "[" + host + "]"
	}
	u.Host = host
	if port != "" {
		u.Host = net.JoinHostPort(strings.Trim(host, "[]"), port)
	}
	decoded, e := url.PathUnescape(u.EscapedPath())
	if e != nil || strings.ContainsAny(decoded, "\\\x00\r\n") || strings.Contains(strings.ToLower(decoded), "%2f") || strings.Contains(strings.ToLower(decoded), "%2e") || strings.Contains(strings.ToLower(decoded), "%5c") {
		return nil, bad
	}
	// Reject ambiguous traversal rather than silently moving scope boundaries.
	for _, part := range strings.Split(decoded, "/") {
		if part == "." || part == ".." {
			return nil, bad
		}
	}
	if strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") {
		return nil, bad
	}
	if !utf8.ValidString(decoded) {
		return nil, bad
	}
	for _, r := range decoded {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return nil, bad
		}
	}
	if decoded == "" {
		decoded = "/"
	}
	if path.Clean(decoded) != strings.TrimSuffix(decoded, "/") && decoded != "/" {
		return nil, bad
	}
	u.Path = decoded
	u.RawPath = ""
	u.Fragment = ""
	u.RawFragment = ""
	return u, nil
}
func newGrabberScope(raw string, depth, pages, candidates int) (sailGrabberScope, error) {
	var out sailGrabberScope
	u, e := canonicalGrabberURL(raw)
	if e == nil && u.Port() != "" {
		return out, errors.New("Grabber supports standard web ports only")
	}
	if e != nil {
		return out, e
	}
	if depth < 0 || depth > 3 || pages < 1 || pages > 50 || candidates < 1 || candidates > 200 {
		return out, errors.New("Grabber limits are out of range")
	}
	dir := path.Dir(u.EscapedPath()) + "/"
	if strings.HasSuffix(u.Path, "/") {
		dir = u.EscapedPath()
	}
	if dir == "//" {
		dir = "/"
	}
	return sailGrabberScope{Start: u.String(), Origin: u.Scheme + "://" + u.Host, Directory: dir, Depth: depth, Pages: pages, Candidates: candidates}, nil
}
func (s sailGrabberScope) resolve(base, reference string) (string, error) {
	b, e := canonicalGrabberURL(base)
	if e != nil || b.Scheme+"://"+b.Host != s.Origin {
		return "", errors.New("Grabber source is outside the selected scope")
	}
	if len(reference) > 4096 || strings.TrimSpace(reference) != reference {
		return "", errors.New("Grabber link is invalid")
	}
	ref, e := url.Parse(reference)
	if e != nil || strings.ContainsAny(reference, "\x00\r\n\\") {
		return "", errors.New("Grabber link is invalid")
	}
	u, e := canonicalGrabberURL(b.ResolveReference(ref).String())
	if e != nil {
		return "", e
	}
	if u.Scheme+"://"+u.Host != s.Origin || !strings.HasPrefix(u.EscapedPath(), s.Directory) {
		return "", errors.New("Grabber link is outside the selected scope")
	}
	return u.String(), nil
}
func (s sailGrabberScope) exploreDepth(depth int) bool { return depth >= 0 && depth <= s.Depth }
