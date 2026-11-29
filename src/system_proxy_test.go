package main

import (
	"errors"
	"net/http"
	"testing"
)

func req(u string) *http.Request { r, _ := http.NewRequest("GET", u, nil); return r }

func TestSystemProxyFor(t *testing.T) {
	cases := []struct {
		name string
		s    winProxySettings
		url  string
		want string
		fail bool
	}{
		{"disabled", winProxySettings{Enabled: false, Server: "p:8080"}, "https://example.com/a", "", false},
		{"single entry applies to http and https", winProxySettings{Enabled: true, Server: "proxy.local:8080"}, "https://example.com/a", "http://proxy.local:8080", false},
		{"per-scheme", winProxySettings{Enabled: true, Server: "http=h1:1;https=h2:2;socks=s:3"}, "https://example.com", "http://h2:2", false},
		{"per-scheme missing means direct", winProxySettings{Enabled: true, Server: "https=h2:2"}, "http://example.com", "", false},
		{"socks only refuses instead of going direct", winProxySettings{Enabled: true, Server: "socks=s:3"}, "http://example.com", "", true},
		{"duplicate scheme key refuses (empty second must not go direct)", winProxySettings{Enabled: true, Server: "http=h1:1;http="}, "http://example.com", "", true},
		{"socks plus explicit https entry uses https", winProxySettings{Enabled: true, Server: "https=h2:2;socks=s:3"}, "https://example.com", "http://h2:2", false},
		{"socks plus missing http entry refuses", winProxySettings{Enabled: true, Server: "https=h2:2;socks=s:3"}, "http://example.com", "", true},
		{"socks entry but host bypassed goes direct", winProxySettings{Enabled: true, Server: "socks=s:3", Override: "*.lan"}, "http://a.lan", "", false},
		{"bypass wildcard", winProxySettings{Enabled: true, Server: "p:1", Override: "*.corp.example;10.*"}, "https://a.corp.example/x", "", false},
		{"bypass ip prefix", winProxySettings{Enabled: true, Server: "p:1", Override: "*.corp.example;10.*"}, "http://10.1.2.3/x", "", false},
		{"not bypassed", winProxySettings{Enabled: true, Server: "p:1", Override: "*.corp.example;10.*"}, "http://example.com/x", "http://p:1", false},
		{"local bypass short host", winProxySettings{Enabled: true, Server: "p:1", Override: "<local>"}, "http://intranet/x", "", false},
		{"local does not bypass dotted host", winProxySettings{Enabled: true, Server: "p:1", Override: "<local>"}, "http://a.b/x", "http://p:1", false},
		{"PAC fails closed even when a server is set", winProxySettings{Enabled: true, Server: "p:1", AutoConfigURL: "http://wpad/x.pac"}, "http://example.com", "", true},
		{"PAC fails closed when proxy disabled", winProxySettings{AutoConfigURL: "http://wpad/x.pac"}, "http://example.com", "", true},
		{"credentials in entry refused", winProxySettings{Enabled: true, Server: "user:pw@p:1"}, "http://example.com", "", true},
		{"path in entry refused", winProxySettings{Enabled: true, Server: "p:1/x"}, "http://example.com", "", true},
		{"no port refused", winProxySettings{Enabled: true, Server: "proxy.local"}, "http://example.com", "", true},
		{"auto-detect flag fails closed", winProxySettings{Enabled: true, Server: "p:1", ConnectionFlags: 0x8 | 0x1}, "http://example.com", "", true},
		{"autoconfig flag fails closed", winProxySettings{ConnectionFlags: 0x4}, "http://example.com", "", true},
		{"manual-only flags are fine", winProxySettings{Enabled: true, Server: "p:1", ConnectionFlags: 0x2 | 0x1}, "http://example.com", "http://p:1", false},
		{"machine-wide policy fails closed", winProxySettings{Enabled: true, Server: "p:1", MachineWide: true}, "http://example.com", "", true},
		{"unknown key refuses", winProxySettings{Enabled: true, Server: "http=h:1;gopher=g:2"}, "http://example.com", "", true},
		{"bare entry inside a list refuses", winProxySettings{Enabled: true, Server: "http=h:1;g:2"}, "http://example.com", "", true},
		{"ftp only refuses", winProxySettings{Enabled: true, Server: "ftp=f:1"}, "http://example.com", "", true},
		{"explicit http only: https goes direct", winProxySettings{Enabled: true, Server: "http=h:1"}, "https://example.com", "", false},
		{"scheme prefix tolerated", winProxySettings{Enabled: true, Server: "http=http://p:9"}, "http://example.com", "http://p:9", false},
	}
	for _, c := range cases {
		u, e := systemProxyFor(c.s, req(c.url))
		if c.fail != (e != nil) {
			t.Fatal(c.name, "error:", e)
		}
		got := ""
		if u != nil {
			got = u.String()
		}
		if got != c.want {
			t.Fatal(c.name, "got", got, "want", c.want)
		}
	}
}

func TestSystemModeIsGatedOffByDefault(t *testing.T) {
	if systemProxyAvailable {
		t.Fatal("system proxy mode must stay gated until VPN and dial-up settings are detected")
	}
	if _, e := normalizeDownloadProxy(DownloadProxy{Mode: "system"}); e == nil {
		t.Fatal("system mode must be refused while gated")
	}
}

func TestSystemModeNormalizesAndClientUsesResolver(t *testing.T) {
	systemProxyAvailable = true
	defer func() { systemProxyAvailable = false }()
	p, e := normalizeDownloadProxy(DownloadProxy{Mode: "system", URL: "http://ignored:1"})
	if e != nil || p.Mode != "system" || p.URL != "" {
		t.Fatal("system mode must normalize without a URL", p, e)
	}
	if _, e := normalizeDownloadProxy(DownloadProxy{Mode: "pac"}); e == nil {
		t.Fatal("unknown modes stay refused")
	}
	// On Linux the reader reports unavailable, so a request through the system mode fails instead of going direct.
	c := transferClientForProxy(DownloadProxy{Mode: "system"})
	tr := c.Transport.(*http.Transport)
	if _, e := tr.Proxy(req("http://example.com")); e == nil && readWindowsProxyUnavailableHere() {
		t.Fatal("system mode must fail closed when the Windows setting cannot be read")
	}
	// A captured sync policy is never left in system mode.
	pol, e := captureSyncPolicy(req("http://example.com/f"), DownloadProxy{Mode: "system"})
	if e == nil && pol.Proxy.Mode == "system" {
		t.Fatal("sync policy must not keep system mode")
	}
}

func TestSystemProxyResolverNeverTurnsAReadErrorIntoDirect(t *testing.T) {
	boom := errors.New("read failed")
	u, e := systemProxyResolver(func() (winProxySettings, error) { return winProxySettings{}, boom })(req("http://example.com"))
	if e == nil || u != nil {
		t.Fatal("a read error must fail the request, not go direct", u, e)
	}
	u, e = systemProxyResolver(func() (winProxySettings, error) {
		return winProxySettings{Enabled: true, Server: "p:1"}, nil
	})(req("http://example.com"))
	if e != nil || u == nil || u.String() != "http://p:1" {
		t.Fatal(u, e)
	}
}

func TestConnectionSettingsFlags(t *testing.T) {
	if f, e := connectionSettingsFlags([]byte{0x46, 0, 0, 0, 1, 0, 0, 0, 0x0B, 0, 0, 0, 9}); e != nil || f != 0x0B {
		t.Fatal(f, e)
	}
	if _, e := connectionSettingsFlags([]byte{1, 2, 3}); e == nil {
		t.Fatal("a short blob must be an error")
	}
}
