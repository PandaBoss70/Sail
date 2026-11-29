package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// VirusTotal URL check before a direct download starts.
//
// What this is: the download address is sent to VirusTotal and its existing
// engine verdicts are read. What it is not: a scan of the file. No file bytes
// are ever sent, and "no detections" is never presented as "safe". The check
// runs only when the user chose "always" or answered Yes for that download.
// The API host is fixed. Redirects are not followed so the key cannot leave it.
const virusTotalBase = "https://www.virustotal.com/api/v3"

var vtOpaque = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

var vtKeyPattern = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// vtCheckable decides whether an address may be sent to a third party at all.
// Anything private, local, credentialed or signed is refused, never altered.
func (a *App) vtCheckable(raw string) string {
	if a.vtTestAllowPrivate {
		return ""
	}
	u, e := url.Parse(raw)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "not-public-address"
	}
	if u.User != nil {
		return "has-credentials"
	}
	if u.Fragment != "" || strings.Contains(raw, "#") {
		return "has-fragment"
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if port := u.Port(); port != "" && port != "80" && port != "443" {
		return "private-address"
	}
	if ip := vtLooseIP(host); ip != nil {
		if vtPrivateIP(ip) {
			return "private-address"
		}
	} else {
		if !strings.Contains(host, ".") || host == "localhost" || strings.HasSuffix(host, ".localhost") {
			return "private-address"
		}
		for _, s := range []string{".local", ".internal", ".lan", ".home", ".corp", ".intranet", ".private", ".home.arpa", ".test", ".example", ".invalid", ".nip.io", ".sslip.io", ".xip.io", ".localtest.me", ".lvh.me"} {
			if strings.HasSuffix(host, s) {
				return "private-address"
			}
		}
		last := host[strings.LastIndex(host, ".")+1:]
		if vtLooseIP(last) != nil || strings.HasPrefix(last, "0x") {
			return "private-address"
		}
	}
	if strings.Contains(u.Path+u.RawQuery, ";") || strings.Contains(strings.ToLower(raw), "%3b") {
		return "secret-like-path"
	}
	segs := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	for i, seg := range segs {
		l := strings.ToLower(seg)
		if strings.Contains(l, "api-key") || strings.Contains(l, "api_key") || strings.Contains(l, "apikey") || vtWordHit(l, vtPathWords) {
			return "secret-like-path"
		}
		if (i < len(segs)-1 || !strings.Contains(seg, ".")) && vtOpaqueValue(seg) {
			return "secret-like-path"
		}
	}
	for name, vals := range u.Query() {
		l := strings.ToLower(name)
		if vtWordHit(l, vtQueryWords) || strings.HasPrefix(l, "x-amz") || strings.HasPrefix(l, "x-goog") || strings.HasPrefix(l, "x-ms") {
			return "signed-or-token-link"
		}
		for _, v := range vals {
			if vtOpaqueValue(v) {
				return "signed-or-token-link"
			}
		}
	}
	return ""
}

var vtPathWords = map[string]bool{"token": true, "secret": true, "signature": true, "password": true, "passwd": true, "credential": true, "credentials": true, "session": true, "jwt": true, "bearer": true, "auth": true}
var vtQueryWords = map[string]bool{"sig": true, "signature": true, "token": true, "key": true, "apikey": true, "secret": true, "auth": true, "authorization": true, "password": true, "pass": true, "passwd": true, "pwd": true, "cred": true, "credential": true, "credentials": true, "expires": true, "session": true, "sessionid": true, "sid": true, "jwt": true, "bearer": true, "code": true, "sv": true, "se": true, "sp": true, "sr": true, "st": true, "skoid": true}

// Whole-word match on the pieces of a name, so "keyword" or "author" pass.
func vtWordHit(s string, words map[string]bool) bool {
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }) {
		if words[w] {
			return true
		}
	}
	return false
}

// A long run of mixed characters, a long hex string or a JWT-looking value.
func vtOpaqueValue(v string) bool {
	if strings.Count(v, ".") == 2 && strings.HasPrefix(v, "eyJ") {
		return true
	}
	if len(v) >= 20 && regexp.MustCompile(`^[0-9a-fA-F]+$`).MatchString(v) && strings.ContainsAny(v, "abcdefABCDEF") && strings.ContainsAny(v, "0123456789") {
		return true
	}
	return len(v) >= 24 && vtOpaque.MatchString(v) && strings.ContainsAny(v, "0123456789") && strings.ContainsAny(v, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
}

func vtPrivateIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() ||
		(ip.To4() != nil && (ip.To4()[0] == 100 && ip.To4()[1]&0xc0 == 64 || ip.To4()[0] == 0 || ip.To4()[0] >= 240))
}

// vtLooseIP parses what browsers and inet_aton accept: 1 to 4 parts, decimal,
// octal or hex, plus ordinary IPv6. nil when the host is not an IP.
func vtLooseIP(h string) net.IP {
	if ip := net.ParseIP(h); ip != nil {
		return ip
	}
	parts := strings.Split(h, ".")
	if len(parts) > 4 {
		return nil
	}
	var vals []uint64
	for _, p := range parts {
		if p == "" {
			return nil
		}
		base := 10
		q := p
		if strings.HasPrefix(p, "0x") || strings.HasPrefix(p, "0X") {
			base, q = 16, p[2:]
			if q == "" {
				q = "0"
			}
		} else if len(p) > 1 && p[0] == '0' {
			base, q = 8, p[1:]
		}
		n, e := strconv.ParseUint(q, base, 64)
		if e != nil {
			return nil
		}
		vals = append(vals, n)
	}
	var total uint64
	for i, n := range vals {
		if i < len(vals)-1 {
			if n > 255 {
				return nil
			}
			total |= n << (8 * uint(3-i))
		} else {
			if n >= uint64(1)<<(8*uint(4-i)) {
				return nil
			}
			total |= n
		}
	}
	return net.IPv4(byte(total>>24), byte(total>>16), byte(total>>8), byte(total))
}

// Release gate. VirusTotal terms for a product like Sail are unresolved, so the
// feature stays off in any packaged build: modes other than "never" and key
// storage are refused, and an old saved ask/always mode pauses instead of
// silently skipping. Flip only after the terms are settled by the owner.
var vtReleaseApproved = false

func (a *App) vtServiceEnabled() bool { return vtReleaseApproved || a.vtTestBase != "" }

func validVirusMode(m string) bool { return m == "" || m == "never" || m == "ask" || m == "always" }

func (a *App) vtBase() string {
	if a.vtTestBase != "" {
		return a.vtTestBase
	}
	return virusTotalBase
}

func (a *App) vtKeyPath() string { return filepath.Join(a.dir, "virustotal.key") }

func (a *App) loadVTKey() (string, bool) {
	if !a.state.VirusKeySet {
		return "", false
	}
	raw, e := os.ReadFile(a.vtKeyPath())
	if e != nil {
		return "", false
	}
	plain, e := unprotectLocal(raw)
	if e != nil || !vtKeyPattern.Match(plain) {
		return "", false
	}
	return string(plain), true
}

// Caller holds a.mu. The key never enters state.json or any state reader. The
// file and the flag change together: a failed save restores both.
func (a *App) saveVTKey(key string) error {
	key = strings.TrimSpace(key)
	if !a.vtServiceEnabled() {
		return errors.New("VirusTotal checking is not available in this build")
	}
	if !vtKeyPattern.MatchString(key) {
		return errors.New("The VirusTotal API key must be 64 hexadecimal characters")
	}
	protected, e := protectLocal([]byte(key))
	if e != nil {
		return errors.New("The API key could not be stored safely")
	}
	oldFile, oldErr := os.ReadFile(a.vtKeyPath())
	tmp := a.vtKeyPath() + ".tmp"
	if e := os.WriteFile(tmp, protected, 0600); e != nil {
		return errors.New("The API key could not be stored safely")
	}
	if e := os.Rename(tmp, a.vtKeyPath()); e != nil {
		os.Remove(tmp)
		return errors.New("The API key could not be stored safely")
	}
	oldFlag := a.state.VirusKeySet
	a.state.VirusKeySet = true
	if e := a.save(); e != nil {
		a.state.VirusKeySet = oldFlag
		if oldErr == nil {
			os.WriteFile(a.vtKeyPath(), oldFile, 0600)
		} else {
			os.Remove(a.vtKeyPath())
		}
		return e
	}
	return nil
}

func (a *App) clearVTKey() error {
	oldFlag := a.state.VirusKeySet
	a.state.VirusKeySet = false
	if e := a.save(); e != nil {
		a.state.VirusKeySet = oldFlag
		return e
	}
	// The flag is already false, so a leftover file can never be used.
	os.Remove(a.vtKeyPath())
	return nil
}

func (a *App) saveVirusMode(mode string) error {
	if !validVirusMode(mode) {
		return errors.New("Invalid VirusTotal mode")
	}
	if (mode == "ask" || mode == "always") && !a.vtServiceEnabled() {
		return errors.New("VirusTotal checking is not available in this build")
	}
	old := a.state.VirusCheckMode
	a.state.VirusCheckMode = mode
	if e := a.save(); e != nil {
		a.state.VirusCheckMode = old
		return e
	}
	return nil
}

type vtResult struct{ State, Detail string }

// Detail strings are fixed labels, never server text.
func vtUnknown(detail string) vtResult { return vtResult{"unknown", detail} }

func (a *App) vtDo(ctx context.Context, proxy DownloadProxy, key, method, path string, form url.Values) (map[string]interface{}, vtResult, bool) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, e := http.NewRequestWithContext(ctx, method, a.vtBase()+path, body)
	if e != nil {
		return nil, vtUnknown("request"), false
	}
	req.Header.Set("x-apikey", key)
	req.Header.Set("Accept", "application/json")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	// Same network policy as the download itself. No anonymity is claimed.
	client := a.transferClientFor(proxy)
	defer client.CloseIdleConnections()
	client.Timeout = 20 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, e := client.Do(req)
	if e != nil {
		return nil, vtUnknown("network"), false
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		return nil, vtUnknown("key-rejected"), false
	case resp.StatusCode == 429:
		return nil, vtUnknown("rate-limit"), false
	case resp.StatusCode != 200:
		return nil, vtUnknown("http-error"), false
	}
	var out map[string]interface{}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out) != nil {
		return nil, vtUnknown("bad-response"), false
	}
	return out, vtResult{}, true
}

func vtNum(m map[string]interface{}, k string) int {
	f, _ := m[k].(float64)
	return int(f)
}

// checkVirusTotalURL sends only the address. Any failure is "unknown".
func (a *App) checkVirusTotalURL(ctx context.Context, proxy DownloadProxy, key, raw string) vtResult {
	sub, bad, ok := a.vtDo(ctx, proxy, key, "POST", "/urls", url.Values{"url": {raw}})
	if !ok {
		return bad
	}
	data, _ := sub["data"].(map[string]interface{})
	id, _ := data["id"].(string)
	if id == "" || strings.ContainsAny(id, "/?#\\ ") {
		return vtUnknown("bad-response")
	}
	wait := a.vtPoll
	if wait == 0 {
		wait = 3 * time.Second
	}
	for i := 0; i < 10; i++ {
		select {
		case <-ctx.Done():
			return vtUnknown("canceled")
		case <-time.After(wait):
		}
		res, bad, ok := a.vtDo(ctx, proxy, key, "GET", "/analyses/"+url.PathEscape(id), nil)
		if !ok {
			return bad
		}
		d, _ := res["data"].(map[string]interface{})
		attrs, _ := d["attributes"].(map[string]interface{})
		if st, _ := attrs["status"].(string); st != "completed" {
			continue
		}
		stats, _ := attrs["stats"].(map[string]interface{})
		if vtNum(stats, "malicious")+vtNum(stats, "suspicious") > 0 {
			return vtResult{"flagged", "engines-flagged"}
		}
		if vtNum(stats, "harmless")+vtNum(stats, "undetected") == 0 {
			return vtUnknown("no-engine-results")
		}
		return vtResult{"no-detections", "url-reputation-only"}
	}
	return vtUnknown("timeout")
}

// virusGate runs at the start of download(). It returns true when the download
// must not start now; it has then set the entry's state. Nothing here picks the
// user's choice for them and a failed or unknown check never starts a download.
//
// Consent is bound to the exact address: VTChoice only counts while
// VTBoundURL equals the entry's current URL, and a "yes" is spent by the
// submission, so a later start asks again.
func (a *App) virusGate(ctx context.Context, j *Job) bool {
	a.mu.Lock()
	if j.IsVideo {
		a.mu.Unlock()
		return false
	}
	mode, raw := a.state.VirusCheckMode, j.URL
	if j.VTBoundURL != raw {
		j.VTChoice, j.VTBoundURL = "", ""
		if j.VTState != "" {
			j.VTState, j.VTDetail = "", ""
		}
	}
	choice := j.VTChoice
	stop := func(status, vt, detail, msg string) bool {
		j.Status, j.VTState, j.VTDetail, j.Error, j.RetryAt = status, vt, detail, msg, 0
		a.save()
		a.mu.Unlock()
		return true
	}
	if mode == "" || mode == "never" || choice == "no" || choice == "checked" {
		if j.VTState == "checking" {
			j.VTState = ""
		}
		a.mu.Unlock()
		return false
	}
	if !a.vtServiceEnabled() {
		return stop("paused", "unknown", "unavailable", "")
	}
	if reason := a.vtCheckable(raw); reason != "" {
		// Not offered as a question: nothing about this address may be sent.
		return stop("paused", "not-checkable", reason, "")
	}
	if mode == "ask" && choice != "yes" {
		return stop("paused", "choice-needed", "", "")
	}
	key, have := a.loadVTKey()
	if !have {
		j.VTChoice = ""
		return stop("paused", "unknown", "no-key", "")
	}
	proxy := j.Proxy
	j.VTChoice = "" // a yes is spent by this submission
	j.VTState, j.VTDetail = "checking", ""
	a.mu.Unlock()
	res := vtResult{}
	if !a.vtTestAllowPrivate {
		if reason := a.vtResolvesPublic(ctx, raw); reason != "" {
			res = vtResult{"not-checkable", reason}
		}
	}
	if res.State == "" {
		res = a.checkVirusTotalURL(ctx, proxy, key, raw)
	}
	a.mu.Lock()
	if j.Status == "paused" || j.Status == "canceled" || j.URL != raw {
		a.mu.Unlock()
		return true
	}
	switch res.State {
	case "no-detections":
		j.VTState, j.VTDetail, j.VTChoice, j.VTBoundURL = res.State, res.Detail, "checked", raw
		a.save()
		a.mu.Unlock()
		return false
	case "not-checkable":
		return stop("paused", "not-checkable", res.Detail, "")
	case "flagged":
		return stop("error", "flagged", res.Detail, "Blocked: VirusTotal engines flagged this address. The download did not start.")
	}
	return stop("paused", "unknown", res.Detail, "")
}

// Explicit per-download answer, bound to the address the user was shown.
// "no" is the user's own override of the check for that address only.
func (a *App) setVirusChoice(id, choice, shownURL string) error {
	if choice != "yes" && choice != "no" {
		return errors.New("Invalid choice")
	}
	for _, j := range a.state.Jobs {
		if j.ID != id {
			continue
		}
		if shownURL == "" || shownURL != j.URL {
			return errors.New("The address changed. Review it again before answering")
		}
		if j.Running || j.Status != "paused" || (j.VTState != "choice-needed" && j.VTState != "unknown" && j.VTState != "not-checkable") {
			return errors.New("This download is not waiting for a VirusTotal choice")
		}
		if choice == "yes" && a.vtCheckable(j.URL) != "" {
			return errors.New("This address cannot be checked with VirusTotal")
		}
		if choice == "yes" && !a.vtServiceEnabled() {
			return errors.New("VirusTotal checking is not available in this build")
		}
		if j.VTState == "not-checkable" && choice != "no" {
			return errors.New("This address cannot be checked with VirusTotal")
		}
		oldC, oldB, oldS, oldE, oldD := j.VTChoice, j.VTBoundURL, j.Status, j.Error, j.VTState
		j.VTChoice, j.VTBoundURL = choice, j.URL
		j.Status, j.Error, j.VTState, j.VTDetail = "queued", "", "", ""
		if e := a.save(); e != nil {
			j.VTChoice, j.VTBoundURL, j.Status, j.Error, j.VTState = oldC, oldB, oldS, oldE, oldD
			return e
		}
		return nil
	}
	return errors.New("Download not found")
}

// While a VirusTotal check applies and has not been answered, Sail does not
// contact the download server at all (no review HEAD, no ZIP range preview).
func (a *App) vtHoldsOrigin(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.VirusCheckMode != "ask" && a.state.VirusCheckMode != "always" {
		return false
	}
	for _, j := range a.state.Jobs {
		if j.ID == id {
			return !j.IsVideo && !((j.VTChoice == "no" || j.VTChoice == "checked") && j.VTBoundURL == j.URL)
		}
	}
	return false
}

const vtHoldMessage = "Sail does not contact the download server until the VirusTotal check is answered"

// vtResolvesPublic is a best-effort local check that a public-looking name does
// not resolve to a private address. DNS can change between this lookup and
// VirusTotal's own request, so it is a safeguard, not a guarantee.
func (a *App) vtResolvesPublic(ctx context.Context, raw string) string {
	u, e := url.Parse(raw)
	if e != nil {
		return "not-public-address"
	}
	host := u.Hostname()
	if vtLooseIP(host) != nil {
		return ""
	}
	lookup := a.vtResolve
	if lookup == nil {
		lookup = func(ctx context.Context, h string) ([]net.IP, error) {
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			addrs, e := net.DefaultResolver.LookupIPAddr(c, h)
			out := make([]net.IP, 0, len(addrs))
			for _, x := range addrs {
				out = append(out, x.IP)
			}
			return out, e
		}
	}
	ips, e := lookup(ctx, host)
	if e != nil || len(ips) == 0 {
		return "unresolvable"
	}
	for _, ip := range ips {
		if vtPrivateIP(ip) {
			return "private-address"
		}
	}
	return ""
}
