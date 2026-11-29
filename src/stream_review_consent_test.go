package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func consentApp(t *testing.T, proxyURL string) (*App, *reviewProxyFixture) {
	s, _ := proxyReviewEnv(t, "93.184.216.34")
	f := startReviewProxy(t, strings.TrimPrefix(s.URL, "https://"), false, "200")
	a := testApp(t)
	a.state.DownloadProxy = DownloadProxy{Mode: "manual", URL: strings.Replace(proxyURL, "PROXY", f.ln.Addr().String(), 1)}
	return a, f
}
func issue(t *testing.T, a *App, u string, override bool) (reviewConsentInfo, int) {
	w := repairRequest(t, a, "manifest-review-consent", map[string]interface{}{"URL": u, "Socks5hOverride": override})
	var info reviewConsentInfo
	json.Unmarshal(w.Body.Bytes(), &info)
	return info, w.Code
}

func TestProxiedReviewRouteRefusesWithoutConsentAndConsentIsOneUse(t *testing.T) {
	a, f := consentApp(t, "http://PROXY")
	const u = "https://example.com/m.m3u8"
	if w := repairRequest(t, a, "manifest-review", map[string]interface{}{"URL": u}); w.Code != 400 || len(f.seen()) != 0 {
		t.Fatal("no consent reviewed", w.Code, f.seen())
	}
	if w := repairRequest(t, a, "manifest-review", map[string]interface{}{"URL": u, "Consent": "guess"}); w.Code != 400 || len(f.seen()) != 0 {
		t.Fatal("bad token reviewed", w.Code)
	}
	info, code := issue(t, a, u, false)
	if code != 200 || info.Host != "example.com" || info.ProxyScheme != "http" || info.Token == "" {
		t.Fatal(code, info)
	}
	w := repairRequest(t, a, "manifest-review", map[string]interface{}{"URL": u, "Consent": info.Token})
	if w.Code != 200 || len(f.seen()) != 2 || f.seen()[0] != "93.184.216.34:443" || f.seen()[1] != f.seen()[0] {
		t.Fatal(w.Code, w.Body.String(), f.seen())
	}
	if w = repairRequest(t, a, "manifest-review", map[string]interface{}{"URL": u, "Consent": info.Token}); w.Code != 400 || len(f.seen()) != 2 {
		t.Fatal("token reused", w.Code)
	}
}

func TestProxiedReviewConsentBindingHostProxyOverrideAndExpiry(t *testing.T) {
	a, f := consentApp(t, "http://PROXY")
	const u = "https://example.com/m.m3u8"
	info, _ := issue(t, a, u, false)
	if w := repairRequest(t, a, "manifest-review", map[string]interface{}{"URL": "https://other.example.net/m.m3u8", "Consent": info.Token}); w.Code != 400 {
		t.Fatal("other host accepted")
	}
	info, _ = issue(t, a, u, false)
	a.state.DownloadProxy.URL = "http://127.0.0.1:9"
	if w := repairRequest(t, a, "manifest-review", map[string]interface{}{"URL": u, "Consent": info.Token}); w.Code != 400 {
		t.Fatal("changed proxy accepted")
	}
	a.state.DownloadProxy.URL = "http://" + f.ln.Addr().String()
	info, _ = issue(t, a, u, false)
	reviewConsentNow = func() time.Time { return time.Now().Add(3 * time.Minute) }
	w := repairRequest(t, a, "manifest-review", map[string]interface{}{"URL": u, "Consent": info.Token})
	reviewConsentNow = time.Now
	if w.Code != 400 || len(f.seen()) != 0 {
		t.Fatal("expired accepted", w.Code)
	}
	info, _ = issue(t, a, u, false)
	if w := repairRequest(t, a, "manifest-review", map[string]interface{}{"URL": u, "Consent": info.Token, "Socks5hOverride": true}); w.Code != 400 {
		t.Fatal("override mismatch accepted")
	}
	if _, code := issue(t, a, "http://example.com/x", false); code != 400 {
		t.Fatal("http link got a notice")
	}
}

func TestProxiedReviewConsentSocks5hNeedsOverrideAndOtherModesRefused(t *testing.T) {
	a := testApp(t)
	a.state.DownloadProxy = DownloadProxy{Mode: "manual", URL: "socks5h://127.0.0.1:1080"}
	if _, code := issue(t, a, "https://example.com/m", false); code != 400 {
		t.Fatal("socks5h notice without override")
	}
	if info, code := issue(t, a, "https://example.com/m", true); code != 200 || !info.Socks5hOverride {
		t.Fatal(code, info)
	}
	for _, p := range []DownloadProxy{{Mode: "system"}, {Mode: "environment"}, {Mode: "direct"}} {
		a.state.DownloadProxy = p
		if _, code := issue(t, a, "https://example.com/m", false); code != 400 {
			t.Fatal("notice issued for", p.Mode)
		}
	}
}

func TestProxiedReviewConsentBindsPortAndRefusesNoProxyBypass(t *testing.T) {
	a, f := consentApp(t, "http://PROXY")
	info, code := issue(t, a, "https://example.com:8443/m.m3u8", false)
	if code != 200 || info.Port != "8443" || info.Host != "example.com" {
		t.Fatal(code, info)
	}
	if w := repairRequest(t, a, "manifest-review", map[string]interface{}{"URL": "https://example.com/m.m3u8", "Consent": info.Token}); w.Code != 400 || len(f.seen()) != 0 {
		t.Fatal("other port accepted", w.Code)
	}
	if info, _ = issue(t, a, "https://example.com/m.m3u8", false); info.Port != "443" {
		t.Fatal("default port", info.Port)
	}
	a.state.DownloadProxy.NoProxy = "example.com"
	if _, code := issue(t, a, "https://example.com/m.m3u8", false); code != 400 {
		t.Fatal("notice issued for a No-proxy host")
	}
}

func TestProxiedReviewRedirectToNoProxyHostRefusedNoDirect(t *testing.T) {
	s, _ := proxyReviewEnv(t, "93.184.216.34")
	f := startReviewProxy(t, strings.TrimPrefix(s.URL, "https://"), false, "200")
	c, _ := proxiedReviewClient(DownloadProxy{Mode: "manual", URL: "http://" + f.ln.Addr().String(), NoProxy: "example.com"}, false)
	if _, e := reviewStreamManifest(context.Background(), c, "https://example.com/m.m3u8"); e == nil || len(f.seen()) != 0 {
		t.Fatal("No-proxy host reviewed or proxy contacted", e, f.seen())
	}
}

func TestManifestReviewModeNames(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("https_proxy", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("all_proxy", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("http_proxy", "")
	for want, p := range map[string]DownloadProxy{
		"direct":          {Mode: "direct"},
		"consent":         {Mode: "manual", URL: "http://127.0.0.1:8080"},
		"consent-socks5h": {Mode: "manual", URL: "socks5h://127.0.0.1:1080"},
		"refused":         {Mode: "system"},
	} {
		if got := manifestReviewMode(p); got != want {
			t.Fatal(want, got)
		}
	}
	// The HTTPS proxy is the one an https review would use, so it decides the mode.
	if got := manifestReviewMode(DownloadProxy{Mode: "manual", URL: "http://127.0.0.1:8080", HTTPSURL: "http://127.0.0.1:8081"}); got != "consent" {
		t.Fatal(got)
	}
}
