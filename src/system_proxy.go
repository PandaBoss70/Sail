package main

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// winProxySettings is what Windows stores for the current user (Internet Options). Sail never fetches or runs a PAC script and
// does not detect WPAD auto-detect: an automatic configuration script makes the system mode refuse rather than guess.
type winProxySettings struct {
	Enabled       bool
	Server        string // "host:port" or "http=host:port;https=host:port;socks=host:port"
	Override      string // ";" separated bypass list, may contain <local>
	AutoConfigURL string
	// From HKCU Connections\DefaultConnectionSettings (0x4 autoconfig script, 0x8 auto-detect) and the HKLM policy that makes proxy
	// settings machine-wide (ProxySettingsPerUser = 0). Either one means the HKCU values above are not the whole story.
	ConnectionFlags uint32
	MachineWide     bool
}

var errSystemProxyPAC = errors.New("This computer uses an automatic proxy script (PAC), which Sail does not support. Choose a manual proxy or direct")
var errSystemProxySocks = errors.New("The Windows proxy settings include a SOCKS proxy, which system mode does not follow. Choose Manual mode to use it, or direct")
var errSystemProxyPolicy = errors.New("Windows applies the proxy settings to the whole computer, which system mode does not follow. Choose a manual proxy or direct")
var errSystemProxyBad = errors.New("The Windows proxy setting is not usable by Sail. Choose a manual proxy or direct")

// systemProxyFor returns the proxy URL (nil for direct) for a request under the given Windows settings. HTTP proxies only: a
// socks entry, credentials, a path or an odd host make it fail closed. No network access happens here.
func systemProxyFor(s winProxySettings, r *http.Request) (*url.URL, error) {
	if s.MachineWide {
		return nil, errSystemProxyPolicy
	}
	if strings.TrimSpace(s.AutoConfigURL) != "" || s.ConnectionFlags&0xC != 0 {
		return nil, errSystemProxyPAC
	}
	if !s.Enabled || strings.TrimSpace(s.Server) == "" {
		return nil, nil
	}
	host := strings.ToLower(r.URL.Hostname())
	if systemProxyBypassed(s.Override, host) {
		return nil, nil
	}
	entry, socksSet := "", false
	if !strings.Contains(s.Server, "=") {
		entry = strings.TrimSpace(s.Server)
	} else {
		explicit := false
		seen := map[string]bool{}
		for _, part := range strings.Split(s.Server, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			k = strings.ToLower(strings.TrimSpace(k))
			if !ok || (k != "http" && k != "https" && k != "ftp" && k != "socks") {
				// an unknown key or a bare entry in a per-scheme list: do not guess what Windows would do
				return nil, errSystemProxyBad
			}
			if seen[k] {
				return nil, errSystemProxyBad // duplicate scheme key: ambiguous, refuse
			}
			seen[k] = true
			if k == "http" || k == "https" {
				explicit = true
			}
			if k == "socks" && strings.TrimSpace(v) != "" {
				socksSet = true
			}
			if k == r.URL.Scheme {
				entry = strings.TrimSpace(v)
			}
		}
		if entry == "" && socksSet {
			// A SOCKS entry may be what Windows uses for this connection. Sail cannot follow it here, so refuse rather than go direct.
			return nil, errSystemProxySocks
		}
		if entry == "" && !explicit {
			return nil, errSystemProxyBad // only ftp or empty entries: not a supported explicit http/https configuration
		}
		if entry == "" {
			return nil, nil // an explicit http or https configuration with no entry for this scheme: Windows connects directly
		}
	}
	entry = strings.TrimPrefix(strings.TrimPrefix(entry, "http://"), "https://")
	if strings.ContainsAny(entry, "/@ ") {
		return nil, errSystemProxyBad
	}
	p, e := normalizeDownloadProxy(DownloadProxy{Mode: "manual", URL: "http://" + entry})
	if e != nil {
		return nil, errSystemProxyBad
	}
	u, _ := url.Parse(p.URL)
	return u, nil
}

// systemProxyBypassed implements the Windows bypass list: ";"-separated host patterns with "*" wildcards, and <local> for host
// names without a dot. Ports in patterns are ignored. Matching is case-insensitive.
func systemProxyBypassed(list, host string) bool {
	for _, tok := range strings.FieldsFunc(list, func(r rune) bool { return r == ';' || r == ',' }) {
		tok = strings.ToLower(strings.TrimSpace(tok))
		if tok == "" {
			continue
		}
		if tok == "<local>" {
			if !strings.Contains(host, ".") && net.ParseIP(host) == nil {
				return true
			}
			continue
		}
		tok = strings.TrimPrefix(strings.TrimPrefix(tok, "http://"), "https://")
		if h, _, e := net.SplitHostPort(tok); e == nil {
			tok = h
		}
		re := "^" + strings.ReplaceAll(regexp.QuoteMeta(tok), `\*`, ".*") + "$"
		if ok, _ := regexp.MatchString(re, host); ok {
			return true
		}
	}
	return false
}

// systemProxyResolver reads the settings on every request, so a change in Internet Options applies to the next transfer.
func systemProxyResolver(read func() (winProxySettings, error)) func(*http.Request) (*url.URL, error) {
	return func(r *http.Request) (*url.URL, error) {
		s, e := read()
		if e != nil {
			return nil, e
		}
		return systemProxyFor(s, r)
	}
}

// connectionSettingsFlags reads the flag word of the DefaultConnectionSettings blob (offset 8, little endian). The layout comes
// from reverse-engineering write-ups, not Microsoft documentation, so a blob that is too short is an error, not "no flags".
func connectionSettingsFlags(b []byte) (uint32, error) {
	if len(b) < 12 {
		return 0, errSystemProxyBad
	}
	return uint32(b[8]) | uint32(b[9])<<8 | uint32(b[10])<<16 | uint32(b[11])<<24, nil
}
