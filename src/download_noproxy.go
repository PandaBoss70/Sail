package main

import (
	"errors"
	"net"
	"strings"
)

// No-proxy list: servers that connect directly even in manual proxy mode. One entry per line.
// An entry without * matches that server and its subdomains (an IP address matches only itself). A * matches any run of
// characters, and may only appear in labels before the last two ("*.example.com", "cdn*.example.com"), so "*", "*.com" and
// "*.example.*" are refused. Matching is linear and bounded. CIDR ranges, ports and IPv6 are not supported.
const (
	noProxyMaxEntries = 100
	noProxyMaxLen     = 253
	noProxyMaxStars   = 8
)

func normalizeNoProxy(raw string) (string, error) {
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.FieldsFunc(raw, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' || r == ';' }) {
		e := strings.ToLower(strings.TrimSpace(line))
		e = strings.TrimSuffix(e, ".")
		if e == "" {
			continue
		}
		if !validNoProxyEntry(e) {
			return "", errors.New("A no-proxy entry must be a server name like example.com, *.example.com or an IPv4 address")
		}
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
		if len(out) > noProxyMaxEntries {
			return "", errors.New("The no-proxy list can hold at most 100 entries")
		}
	}
	return strings.Join(out, "\n"), nil
}

func validNoProxyEntry(e string) bool {
	if len(e) > noProxyMaxLen || strings.Count(e, "*") > noProxyMaxStars {
		return false
	}
	for _, c := range e {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '*') {
			return false
		}
	}
	labels := strings.Split(e, ".")
	for i, l := range labels {
		if l == "" {
			return false
		}
		if strings.Contains(l, "*") && i >= len(labels)-2 {
			return false
		}
	}
	return true
}

func noProxyEntries(list string) []string {
	if list == "" {
		return nil
	}
	return strings.Split(list, "\n")
}

func noProxyMatch(entries []string, host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if len(entries) == 0 || host == "" || len(host) > noProxyMaxLen {
		return false
	}
	isIP := net.ParseIP(host) != nil
	for _, e := range entries {
		if len(e) > noProxyMaxLen || strings.Count(e, "*") > noProxyMaxStars {
			continue
		}
		if !strings.Contains(e, "*") {
			if host == e || (!isIP && net.ParseIP(e) == nil && strings.HasSuffix(host, "."+e)) {
				return true
			}
			continue
		}
		if isIP {
			continue
		}
		for h := host; ; {
			if globMatch(strings.Split(e, "*"), h) {
				return true
			}
			i := strings.IndexByte(h, '.')
			if i < 0 {
				break
			}
			h = h[i+1:]
		}
	}
	return false
}

// globMatch matches s against pieces split on "*": first piece is a prefix, last a suffix, the middle ones appear in order.
func globMatch(parts []string, s string) bool {
	first, last := parts[0], parts[len(parts)-1]
	if len(parts) == 1 {
		return s == first
	}
	if len(s) < len(first)+len(last) || !strings.HasPrefix(s, first) || !strings.HasSuffix(s, last) {
		return false
	}
	s = s[len(first) : len(s)-len(last)]
	for _, m := range parts[1 : len(parts)-1] {
		i := strings.Index(s, m)
		if i < 0 {
			return false
		}
		s = s[i+len(m):]
	}
	return true
}
