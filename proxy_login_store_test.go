package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func proxyLoginOn(t *testing.T) {
	proxyLoginEnabled = true
	t.Cleanup(func() { proxyLoginEnabled = false })
}

func newProxyTestStore(t *testing.T) (*proxyLoginStore, string) {
	dir := t.TempDir()
	return newProxyLoginStore(dir, fakeProtector{real: true}), dir
}

func TestProxyLoginGateOffIsInert(t *testing.T) {
	s, _ := newProxyTestStore(t)
	if _, e := s.Add("http://127.0.0.1:8080", "u", []byte("p"), false); !errors.Is(e, errProxyLoginOff) {
		t.Fatal(e)
	}
	if _, _, e := s.Resolve(strings.Repeat("a", 24), "http://127.0.0.1:8080"); !errors.Is(e, errProxyLoginOff) {
		t.Fatal(e)
	}
	if _, e := normalizeDownloadProxy(DownloadProxy{Mode: "manual", URL: "http://127.0.0.1:8080", CredentialID: strings.Repeat("a", 24)}); !errors.Is(e, errProxyLoginOff) {
		t.Fatal("a setting naming a login must be refused while the gate is off:", e)
	}
	a := testApp(t)
	if e := a.saveDownloadProxy(DownloadProxy{Mode: "manual", URL: "http://127.0.0.1:8080", CredentialID: strings.Repeat("a", 24)}); e == nil {
		t.Fatal("must refuse")
	}
	if a.state.DownloadProxy.CredentialID != "" {
		t.Fatal("state changed")
	}
}

func TestProxyLoginLeavesSiteLoginsUntouched(t *testing.T) {
	proxyLoginOn(t)
	dir := t.TempDir()
	site := newCredentialStore(dir, fakeProtector{real: true})
	if _, e := site.Add("https://files.example", "bob", []byte("s3cretPASS")); e != nil {
		t.Fatal(e)
	}
	before, _ := os.ReadFile(filepath.Join(dir, "credentials.json"))
	listBefore, _ := site.List()
	ps := newProxyLoginStore(dir, fakeProtector{real: true})
	v, e := ps.Add("http://127.0.0.1:8080", "pu", []byte("pw"), false)
	if e != nil {
		t.Fatal(e)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "credentials.json"))
	if !bytes.Equal(before, after) {
		t.Fatal("the site-login file changed byte for byte")
	}
	listAfter, _ := site.List()
	if len(listAfter) != 1 || listAfter[0] != listBefore[0] {
		t.Fatal("site list changed", listAfter)
	}
	if n, _ := site.Damaged(); n != 0 {
		t.Fatal("proxy logins must not count as damaged site logins")
	}
	if n, _ := site.RemoveDamaged(); n != 0 {
		t.Fatal("RemoveDamaged touched something")
	}
	if l, _ := ps.List(); len(l) != 1 || l[0].ID != v.ID {
		t.Fatal("proxy login lost", l)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "credentials.json")); !bytes.Equal(before, b) {
		t.Fatal("RemoveDamaged rewrote the site file")
	}
	// an old install: no proxy file at all, the site store behaves exactly as before
	dir2 := t.TempDir()
	os.WriteFile(filepath.Join(dir2, "credentials.json"), before, 0o600)
	old := newCredentialStore(dir2, fakeProtector{real: true})
	if l, e := old.List(); e != nil || len(l) != 1 || l[0].Username != "bob" {
		t.Fatal("an existing site-login file must load unchanged", l, e)
	}
	if l, e := newProxyLoginStore(dir2, fakeProtector{real: true}).List(); e != nil || len(l) != 0 {
		t.Fatal(l, e)
	}
	// the site client cannot use a proxy login id, and the proxy store cannot resolve a site login id
	if _, _, e := site.Client(v.ID, &http.Client{Transport: http.DefaultTransport}); e == nil {
		t.Fatal("site client must not open a proxy login")
	}
	sv, _ := site.List()
	if _, _, e := ps.Resolve(sv[0].ID, "http://127.0.0.1:8080"); e == nil {
		t.Fatal("proxy store must not open a site login")
	}
}

func TestProxyLoginBindingAndTamperFailClosed(t *testing.T) {
	proxyLoginOn(t)
	s, dir := newProxyTestStore(t)
	a, e := s.Add("http://127.0.0.1:8080", "pu", []byte("pw-A"), false)
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.Add("socks5://127.0.0.1:1080", "pu", []byte("pw-B"), false)
	if e != nil {
		t.Fatal(e)
	}
	if u, p, e := s.Resolve(a.ID, "HTTP://127.0.0.1:8080"); e != nil || u != "pu" || p != "pw-A" {
		t.Fatal("same endpoint, other spelling:", u, p, e)
	}
	for name, ep := range map[string]string{
		"other port":   "http://127.0.0.1:8081",
		"other host":   "http://127.0.0.2:8080",
		"other scheme": "socks5://127.0.0.1:8080",
		"socks5h":      "socks5h://127.0.0.1:8080",
	} {
		if _, _, e := s.Resolve(a.ID, ep); !errors.Is(e, errProxyLoginMismatch) {
			t.Fatal(name, "must be a mismatch, got:", e)
		}
	}
	if _, _, e := s.Resolve(strings.Repeat("0", 24), "http://127.0.0.1:8080"); !errors.Is(e, errProxyLoginMissing) {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "proxy-logins.json")
	orig, _ := os.ReadFile(path)
	var recs []map[string]interface{}
	mutate := func(f func([]map[string]interface{})) {
		json.Unmarshal(orig, &recs)
		f(recs)
		out, _ := json.Marshal(recs)
		os.WriteFile(path, out, 0o600)
	}
	defer os.WriteFile(path, orig, 0o600)
	cases := map[string]func([]map[string]interface{}){
		"kind basic":      func(r []map[string]interface{}) { r[0]["kind"] = "basic" },
		"unknown kind":    func(r []map[string]interface{}) { r[0]["kind"] = "x" },
		"endpoint edited": func(r []map[string]interface{}) { r[0]["endpoint"] = "http://127.0.0.1:9999" },
		"sealed swapped":  func(r []map[string]interface{}) { r[0]["sealed"] = r[1]["sealed"] },
		"user edited":     func(r []map[string]interface{}) { r[0]["username"] = "other" },
		"bad id":          func(r []map[string]interface{}) { r[0]["id"] = "zz" },
		"empty sealed":    func(r []map[string]interface{}) { r[0]["sealed"] = "" },
		"garbage sealed": func(r []map[string]interface{}) {
			r[0]["sealed"] = base64.StdEncoding.EncodeToString([]byte("garbage"))
		},
	}
	for name, f := range cases {
		mutate(f)
		ep := "http://127.0.0.1:8080"
		id := a.ID
		if name == "endpoint edited" {
			ep = "http://127.0.0.1:9999"
		}
		if name == "bad id" {
			id = "zz"
		}
		if _, _, e := s.Resolve(id, ep); e == nil {
			t.Fatal("tampered record must fail closed:", name)
		}
		os.WriteFile(path, orig, 0o600)
	}
	_ = b
	// whole-file damage
	os.WriteFile(path, []byte("{not json"), 0o600)
	if _, _, e := s.Resolve(a.ID, "http://127.0.0.1:8080"); e == nil {
		t.Fatal("damaged file must fail closed")
	}
	// a proxy record placed in the site-login file is damaged there and never opened
	os.WriteFile(path, orig, 0o600)
	site := newCredentialStore(dir, fakeProtector{real: true})
	os.WriteFile(filepath.Join(dir, "credentials.json"), orig, 0o600)
	if l, _ := site.List(); len(l) != 0 {
		t.Fatal("site store must not list proxy records", l)
	}
	if _, _, e := site.open(a.ID); e == nil {
		t.Fatal("site store must not open a proxy record")
	}
}

func TestProxyLoginRemoteRefusedByDefault(t *testing.T) {
	proxyLoginOn(t)
	s, dir := newProxyTestStore(t)
	for _, ep := range []string{"http://proxy.corp.example:3128", "socks5://8.8.8.8:1080", "http://203.0.113.5:8080"} {
		if _, e := s.Add(ep, "u", []byte("p"), false); !errors.Is(e, errProxyLoginRemote) {
			t.Fatal(ep, "must be refused, got:", e)
		}
	}
	for _, ep := range []string{"http://127.0.0.1:8080", "http://localhost:3128", "http://192.168.1.2:8080", "http://10.1.2.3:8080", "http://[::1]:8080", "socks5://172.16.0.9:1080"} {
		if _, e := s.Add(ep, "u"+ep[len(ep)-3:], []byte("p"), false); e != nil {
			t.Fatal(ep, "local proxy must be allowed:", e)
		}
	}
	// only an explicit owner flag allows a remote proxy; flipping the flag in the file does not
	v, e := s.Add("http://proxy.corp.example:3128", "u", []byte("p"), true)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e := s.Resolve(v.ID, "http://proxy.corp.example:3128"); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "proxy-logins.json")
	raw, _ := os.ReadFile(path)
	var recs []map[string]interface{}
	json.Unmarshal(raw, &recs)
	for _, r := range recs {
		if r["id"] == v.ID {
			delete(r, "remote")
		}
	}
	out, _ := json.Marshal(recs)
	os.WriteFile(path, out, 0o600)
	if _, _, e := s.Resolve(v.ID, "http://proxy.corp.example:3128"); e == nil {
		t.Fatal("a remote record with the flag removed must fail closed")
	}
	for _, bad := range []string{"http://u:p@127.0.0.1:8080", "http://127.0.0.1", "http://127.0.0.1:8080/x", "ftp://127.0.0.1:21", "http://127.0.0.1:0", "http://127.0.0.1:99999", "http://127.0.0.1:8080?x=1"} {
		if _, e := s.Add(bad, "z", []byte("p"), false); !errors.Is(e, errProxyLoginEndpoint) {
			t.Fatal(bad, "must be an endpoint error, got:", e)
		}
	}
}

func TestProxyLoginNonManualNamingLoginFailsClosed(t *testing.T) {
	proxyLoginOn(t)
	id := strings.Repeat("ab", 12)
	st := &proxyLoginStore{}
	if _, e := proxyAuthWith(st, DownloadProxy{Mode: "direct", CredentialID: id}); !errors.Is(e, errProxyLoginMismatch) {
		t.Fatal("a non-manual proxy naming a login must fail closed, got:", e)
	}
}

func TestProxyLoginIsDeviceLocal(t *testing.T) {
	proxyLoginOn(t)
	id := strings.Repeat("ab", 12)
	p := DownloadProxy{Mode: "manual", URL: "http://127.0.0.1:8080", CredentialID: id}
	// a captured synchronization policy never carries the reference, and the check refuses one that does
	plan, e := planSailSyncTransfer("https://files.example/a.bin", "", "", p)
	if e != nil {
		t.Fatal(e)
	}
	pol := plan.Policy
	if pol.Proxy.CredentialID != "" || pol.Proxy.HTTPSCredentialID != "" || pol.Proxy.URL != "http://127.0.0.1:8080" {
		t.Fatal("sync policy must keep the address and drop the login:", pol.Proxy)
	}
	if _, e := checkCapturedSailSyncBaseline(context.Background(), sailSyncVerifiedBaseline{Policy: sailSyncPolicy{Proxy: p}}); e == nil || e.Error() != "Synchronization captured policy needs review" {
		t.Fatal("a baseline policy that names a proxy login must need review")
	}
	// what the page and the extension read has no reference, while the saved state keeps it
	a := testApp(t)
	a.state.DownloadProxy = p
	a.state.Jobs = append(a.state.Jobs, &Job{ID: "j1", Proxy: p}, &Job{ID: "j2"})
	safe := a.syncSafeState()
	raw, _ := json.Marshal(safe)
	if strings.Contains(string(raw), id) || safe.DownloadProxy.URL != "http://127.0.0.1:8080" {
		t.Fatal("the reference reached the page state", safe.DownloadProxy)
	}
	if a.state.DownloadProxy.CredentialID != id || a.state.Jobs[0].Proxy.CredentialID != id {
		t.Fatal("saved state lost the reference")
	}
	// outside manual mode the references are cleared
	n, e := normalizeDownloadProxy(DownloadProxy{Mode: "direct", CredentialID: id, HTTPSCredentialID: id})
	if e != nil || n.CredentialID != "" || n.HTTPSCredentialID != "" {
		t.Fatal(n, e)
	}
	// an https login needs the https proxy
	if _, e := normalizeDownloadProxy(DownloadProxy{Mode: "manual", URL: "http://127.0.0.1:8080", HTTPSCredentialID: id}); e == nil {
		t.Fatal("https login without https proxy must be refused")
	}
	if _, e := normalizeDownloadProxy(DownloadProxy{Mode: "manual", URL: "http://127.0.0.1:8080", CredentialID: "short"}); e == nil {
		t.Fatal("malformed id must be refused")
	}
}

func TestProxyLoginResolverFailsClosedAndWorksEndToEnd(t *testing.T) {
	proxyLoginOn(t)
	a := testApp(t)
	a.proxyLogins = newProxyLoginStore(t.TempDir(), fakeProtector{real: true})
	var hits int32
	seen := &proxyAuthSeen{}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("pu:pw-E2E"))
	px := authProxy(seen, want)
	defer px.Close()
	counting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&hits, 1); w.WriteHeader(500) }))
	defer counting.Close()
	// a named login that does not exist: the request is never made
	missing := DownloadProxy{Mode: "manual", URL: counting.URL, CredentialID: strings.Repeat("c", 24)}
	c := a.transferClientFor(missing)
	if _, e := c.Get("http://example.invalid/"); !errors.Is(e, errProxyLoginMissing) {
		t.Fatal("missing login must refuse the request:", e)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatal("the proxy was contacted without its login")
	}
	// save the login for the real fixture proxy and for another one
	good, e := a.proxyLoginStore().Add(px.URL, "pu", []byte("pw-E2E"), false)
	if e != nil {
		t.Fatal(e)
	}
	other, e := a.proxyLoginStore().Add(counting.URL, "pu", []byte("pw-E2E"), false)
	if e != nil {
		t.Fatal(e)
	}
	// the setting cannot name a login that belongs to another proxy
	if e := a.saveDownloadProxy(DownloadProxy{Mode: "manual", URL: px.URL, CredentialID: other.ID}); !errors.Is(e, errProxyLoginMismatch) {
		t.Fatal("mismatched login must not be saved:", e)
	}
	if a.state.DownloadProxy.CredentialID != "" {
		t.Fatal("state changed after a refused save")
	}
	a.mu.Lock()
	e = a.saveDownloadProxy(DownloadProxy{Mode: "manual", URL: px.URL, CredentialID: good.ID})
	a.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	c = a.transferClientFor(a.state.DownloadProxy)
	res, e := c.Get("http://example.invalid/ok")
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "plain-via-proxy" || len(seen.plain) != 1 || seen.plain[0] != want {
		t.Fatal(string(b), seen.plain)
	}
	// deleting the login mid-way: the next client refuses
	if e := a.proxyLoginStore().Delete(good.ID); e != nil {
		t.Fatal(e)
	}
	c = a.transferClientFor(a.state.DownloadProxy)
	if _, e := c.Get("http://example.invalid/again"); !errors.Is(e, errProxyLoginMissing) {
		t.Fatal(e)
	}
	if len(seen.plain) != 1 {
		t.Fatal("no request may reach the proxy after the login is gone")
	}
	// the secret never shows in an error
	if e != nil && strings.Contains(e.Error(), "pw-E2E") {
		t.Fatal("secret in error")
	}
}

func TestProxyLoginRefusedMessageForProxy407(t *testing.T) {
	if humanHTTP(407) != errProxyLoginRefused.Error() || humanHTTP(404) != "Server returned HTTP 404" {
		t.Fatal("407 must read as a refused proxy login and other statuses stay as they are")
	}
}

// Every caller that reads through a saved proxy setting must apply its login or refuse. A setting that names a login
// never reaches a client without it.
func TestProxyLoginNeverReachesAnUnauthenticatedClient(t *testing.T) {
	proxyLoginOn(t)
	a := testApp(t)
	a.proxyLogins = newProxyLoginStore(t.TempDir(), fakeProtector{real: true})
	var hits int32
	counting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&hits, 1); w.WriteHeader(500) }))
	defer counting.Close()
	named := DownloadProxy{Mode: "manual", URL: counting.URL, CredentialID: strings.Repeat("c", 24)}
	// the builder with no login store refuses a setting that names a login
	if _, e := transferClientForProxy(named).Get("http://example.invalid/"); e == nil {
		t.Fatal("the unauthenticated builder must refuse a named login")
	}
	if _, e := previewRemoteZIP(context.Background(), "http://example.invalid/a.zip", "", "", named); e == nil {
		t.Fatal("ZIP preview without a login store must refuse")
	}
	// the app paths refuse a login that is missing, without contacting the proxy
	if _, e := previewRemoteZIPClient(context.Background(), a.transferClientFor(named), "http://example.invalid/a.zip", "", ""); !errors.Is(e, errProxyLoginMissing) {
		t.Fatal("ZIP preview must refuse a missing login:", e)
	}
	a.vtTestBase = "http://vt.invalid/api"
	if _, _, ok := a.vtDo(context.Background(), named, "k", "GET", "/x", nil); ok {
		t.Fatal("VirusTotal must not succeed through a missing login")
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatal("the proxy was contacted without its login")
	}
	// with the login saved, VirusTotal and the preview send it to the proxy
	seen := &proxyAuthSeen{}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("pu:pw-V"))
	px := authProxy(seen, want)
	defer px.Close()
	v, e := a.proxyLoginStore().Add(px.URL, "pu", []byte("pw-V"), false)
	if e != nil {
		t.Fatal(e)
	}
	ok := DownloadProxy{Mode: "manual", URL: px.URL, CredentialID: v.ID}
	a.vtDo(context.Background(), ok, "k", "GET", "/x", nil)
	previewRemoteZIPClient(context.Background(), a.transferClientFor(ok), "http://example.invalid/a.zip", "", "")
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if len(seen.plain) < 2 {
		t.Fatal("expected both requests at the proxy:", len(seen.plain))
	}
	for _, g := range seen.plain {
		if g != want {
			t.Fatal("a request reached the proxy without its login")
		}
	}
}

// A proxy that refuses the login (407, on CONNECT and on plain forwarding) reads as the distinct proxy-login message on
// every transfer path that maps errors, not as a generic HTTP or network error.
func TestProxyLogin407ReadsAsRefusedLogin(t *testing.T) {
	seen := &proxyAuthSeen{}
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("x")) }))
	defer origin.Close()
	px := authProxy(seen, "Basic never-matches")
	defer px.Close()
	transferTestTLS = origin.Client().Transport.(*http.Transport).TLSClientConfig
	defer func() { transferTestTLS = nil }()
	c := transferClientForProxy(DownloadProxy{Mode: "manual", URL: px.URL})
	defer c.CloseIdleConnections()
	_, e := c.Get(origin.URL)
	if e == nil || transferErrorFor(&Job{}, e) != errProxyLoginRefused || transferErrorFor(nil, e) != errProxyLoginRefused {
		t.Fatal("CONNECT 407 must read as a refused proxy login:", e)
	}
	if (dynamicHTTPStatusError{Status: 407}).Error() != errProxyLoginRefused.Error() || (dynamicHTTPStatusError{Status: 407}).transient() {
		t.Fatal("dynamic 407 must be the refused-login message and not retried")
	}
	if proxyRefusalError(errors.New("other")).Error() != "other" || proxyRefusalError(nil) != nil {
		t.Fatal("other errors must pass through")
	}
}

func TestProxyLogin407OnTheDownloadPath(t *testing.T) {
	for _, connections := range []int{1, 4} {
		var hits int32
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&hits, 1)
			w.Header().Set("Proxy-Authenticate", `Basic realm="p"`)
			w.WriteHeader(407)
		}))
		a := testApp(t)
		a.state.MaxConnections = connections
		j := &Job{ID: "p407", URL: "http://unresolvable.invalid/a.bin", Name: "a.bin", Status: "downloading", Running: true, Folder: t.TempDir(), Proxy: DownloadProxy{Mode: "manual", URL: proxy.URL}}
		a.state.Jobs = []*Job{j}
		a.download(context.Background(), j)
		proxy.Close()
		if j.Status == "complete" || !strings.Contains(j.Error, errProxyLoginRefused.Error()) || atomic.LoadInt32(&hits) == 0 {
			t.Fatal(connections, "connections: want the refused-login message, got", j.Status, j.Error)
		}
	}
}

// The probe, span, worker and bind paths each report a proxy that refuses the login (plain 407 and CONNECT 407) with the
// distinct message.
func TestProxyLogin407OnProbeSpanWorkerAndBind(t *testing.T) {
	seen := &proxyAuthSeen{}
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("x")) }))
	defer origin.Close()
	px := authProxy(seen, "Basic never-matches")
	defer px.Close()
	transferTestTLS = origin.Client().Transport.(*http.Transport).TLSClientConfig
	defer func() { transferTestTLS = nil }()
	for _, target := range []string{"http://unresolvable.invalid/a.bin", origin.URL} {
		pol := DownloadProxy{Mode: "manual", URL: px.URL}
		newClient := func() *http.Client { return transferClientForProxy(pol) }
		newReq := func(ctx context.Context) (*http.Request, error) {
			return http.NewRequestWithContext(ctx, "GET", target, nil)
		}
		want := func(what string, e error) {
			if e == nil || !strings.Contains(e.Error(), errProxyLoginRefused.Error()) {
				t.Fatal(target, what, "must read as a refused proxy login, got:", e)
			}
		}
		c := newClient()
		_, _, _, e := probeDynamicResource(context.Background(), c, newReq)
		want("probe", e)
		layout, _ := initialDynamicLayout(2<<20, `"v1"`, 1)
		dir := t.TempDir()
		want("span", downloadDynamicSpan(context.Background(), DynamicTransfer{Layout: layout, Directory: dir, Client: c, Request: newReq}, layout, 0, 0))
		w, e := openConfirmedDynamicWorker(context.Background(), t.TempDir(), layout, 0, DynamicPartSeal{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()})
		if e != nil {
			t.Fatal(e)
		}
		req, _ := newReq(context.Background())
		_, e = w.download(context.Background(), c, req, nil)
		w.close()
		want("worker", e)
		c.CloseIdleConnections()
		a := testApp(t)
		j := &Job{ID: "b", URL: target, Proxy: pol}
		a.state.Jobs = []*Job{j}
		_, _, e = a.probeBind(context.Background(), j)
		want("bind", e)
	}
}
