package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProxyNormalizeCaptureRollback(t *testing.T) {
	for _, raw := range []string{"https://example.test:80", "http://user:pass@example.test:80", "http://example.test", "http://example.test:0", "http://example.test:65536", "http://example.test:80/", "http://example.test:80?x", "http://example.test:80#x", "http://ex ample:80"} {
		if _, e := normalizeDownloadProxy(DownloadProxy{"manual", raw, "", "", "", ""}); e == nil {
			t.Fatal(raw)
		}
	}
	for _, raw := range []string{"http://EXAMPLE.test:8080", "http://[::1]:8080"} {
		if _, e := normalizeDownloadProxy(DownloadProxy{"manual", raw, "", "", "", ""}); e != nil {
			t.Fatal(raw, e)
		}
	}
	a := testApp(t)
	old := a.settingsTokens()["download-proxy"]
	p := DownloadProxy{"manual", "http://127.0.0.1:8011", "", "", "", ""}
	if e := a.saveDownloadProxy(p); e != nil {
		t.Fatal(e)
	}
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://example.test/a", "Name": "a.bin"})
	if w.Code != 200 || a.state.Jobs[0].Proxy != p {
		t.Fatal(w.Code)
	}
	b, e := newApp(a.dir)
	if e != nil || b.state.Jobs[0].Proxy != p {
		t.Fatal(e)
	}
	w = repairRequest(t, a, "download-proxy", map[string]interface{}{"DownloadProxy": DownloadProxy{Mode: "direct"}, "ExpectedSettingsToken": old})
	if w.Code != 409 {
		t.Fatal(w.Code)
	}
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	if e := a.saveDownloadProxy(DownloadProxy{Mode: "direct"}); e == nil || a.state.DownloadProxy != p {
		t.Fatal("rollback", e)
	}
}
func TestProxyHTTPActualDirectParallelAndNoFallback(t *testing.T) {
	payload := bytes.Repeat([]byte("proxy-actual"), 160000)
	for _, connections := range []int{1, 4} {
		t.Run(string(rune('0'+connections)), func(t *testing.T) {
			var proxied atomic.Int32
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				proxied.Add(1)
				if !r.URL.IsAbs() || r.URL.Host != "unresolvable.invalid" {
					t.Error(r.URL)
				}
				w.Header().Set("ETag", `"proxy"`)
				http.ServeContent(w, r, "a.bin", time.Time{}, bytes.NewReader(payload))
			}))
			defer proxy.Close()
			a := testApp(t)
			a.state.MaxConnections = connections
			j := &Job{ID: "proxy", URL: "http://unresolvable.invalid/a.bin", Name: "a.bin", Status: "downloading", Running: true, Folder: t.TempDir(), Proxy: DownloadProxy{"manual", proxy.URL, "", "", "", ""}}
			a.state.Jobs = []*Job{j}
			a.download(context.Background(), j)
			if j.Status != "complete" {
				t.Fatal(j.Error)
			}
			final, _ := a.paths(j)
			got, _ := os.ReadFile(final)
			if !bytes.Equal(got, payload) || proxied.Load() < 2 {
				t.Fatal("not proxy exact")
			}
		})
	}
	var origin atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { origin.Add(1); w.Write([]byte("direct")) }))
	defer server.Close()
	for _, status := range []int{407, 502} {
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
		c := transferClientForProxy(DownloadProxy{"manual", proxy.URL, "", "", "", ""})
		res, e := c.Get(server.URL)
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		c.CloseIdleConnections()
		proxy.Close()
		if res.StatusCode != status || origin.Load() != 0 {
			t.Fatal("direct fallback", origin.Load())
		}
	}
	c := transferClientForProxy(DownloadProxy{"manual", "http://127.0.0.1:1", "", "", "", ""})
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	if _, e := c.Do(req); e == nil || origin.Load() != 0 {
		t.Fatal("unavailable proxy bypass")
	}
}
func TestProxyCONNECTTLSAndCancellation(t *testing.T) {
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("verified-through-connect")) }))
	defer origin.Close()
	var connects atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" {
			w.WriteHeader(400)
			return
		}
		connects.Add(1)
		target, e := net.DialTimeout("tcp", r.Host, time.Second)
		if e != nil {
			w.WriteHeader(502)
			return
		}
		h, _, e := w.(http.Hijacker).Hijack()
		if e != nil {
			target.Close()
			return
		}
		defer h.Close()
		defer target.Close()
		io.WriteString(h, "HTTP/1.1 200 Connection Established\r\n\r\n")
		done := make(chan struct{})
		go func() { io.Copy(target, h); target.Close(); close(done) }()
		io.Copy(h, target)
		h.Close()
		<-done
	}))
	defer proxy.Close()
	client := transferClientForProxy(DownloadProxy{"manual", proxy.URL, "", "", "", ""})
	defer client.CloseIdleConnections()
	if _, e := client.Get(origin.URL); e == nil {
		t.Fatal("untrusted cert accepted")
	}
	cert, e := x509.ParseCertificate(origin.TLS.Certificates[0].Certificate[0])
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	transport := client.Transport.(*http.Transport)
	transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	res, e := client.Get(origin.URL)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "verified-through-connect" || connects.Load() < 2 {
		t.Fatal("CONNECT payload", connects.Load())
	}
	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer blocked.Close()
	cancelClient := transferClientForProxy(DownloadProxy{"manual", blocked.URL, "", "", "", ""})
	defer cancelClient.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, "GET", origin.URL, nil)
	start := time.Now()
	if _, e := cancelClient.Do(request); e == nil || time.Since(start) > time.Second {
		t.Fatal("CONNECT cancellation", e)
	}
}
func TestProxyInvalidPolicyFailsClosed(t *testing.T) {
	for _, p := range []DownloadProxy{{Mode: "unknown"}, {Mode: "manual", URL: "bad"}} {
		c := transferClientForProxy(p)
		req, _ := http.NewRequest("GET", "http://127.0.0.1:1", nil)
		if _, e := c.Do(req); e == nil {
			t.Fatal("invalid proxy accepted")
		}
	}
	if p, e := normalizeDownloadProxy(DownloadProxy{}); e != nil || p.Mode != "environment" {
		t.Fatal(e)
	}
}

func TestProxyEnvironmentSubprocess(t *testing.T) {
	if os.Getenv("SAIL_PROXY_CHILD") == "1" {
		client := transferClientForProxy(DownloadProxy{})
		defer client.CloseIdleConnections()
		response, e := client.Get("http://proxy-origin.invalid/file")
		if e != nil {
			t.Fatal(e)
		}
		b, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if string(b) != "environment-proxy" {
			t.Fatal(string(b))
		}
		a := testApp(t)
		a.state.MaxConnections = 1
		j := &Job{ID: "env", URL: "http://proxy-origin.invalid/file", Name: "env.bin", Folder: t.TempDir(), Status: "downloading", Running: true}
		a.state.Jobs = []*Job{j}
		a.download(context.Background(), j)
		p, _ := a.paths(j)
		data, _ := os.ReadFile(p)
		if j.Status != "complete" || string(data) != "environment-proxy" {
			t.Fatal(j.Status, j.Error)
		}
		return
	}
	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.Write([]byte("environment-proxy")) }))
	defer proxy.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestProxyEnvironmentSubprocess$")
	cmd.Env = append(os.Environ(), "SAIL_PROXY_CHILD=1", "HTTP_PROXY="+proxy.URL, "http_proxy="+proxy.URL, "HTTPS_PROXY="+proxy.URL, "NO_PROXY=", "no_proxy=")
	if output, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(output))
	}
	if hits.Load() < 2 {
		t.Fatal(hits.Load())
	}
}
func TestProxyIPv6AndIdleCleanup(t *testing.T) {
	ln, e := net.Listen("tcp6", "[::1]:0")
	if e != nil {
		t.Fatal("IPv6 proxy test unavailable", e)
	}
	var idle atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ipv6-proxy")) }))
	s.Listener = ln
	s.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			idle.Add(1)
		}
	}
	s.Start()
	defer s.Close()
	client := transferClientForProxy(DownloadProxy{"manual", s.URL, "", "", "", ""})
	res, e := client.Get("http://unresolvable.invalid/a")
	if e != nil {
		t.Fatal(e)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	client.CloseIdleConnections()
	for i := 0; i < 100 && idle.Load() == 0; i++ {
		time.Sleep(time.Millisecond)
	}
	if idle.Load() == 0 {
		t.Fatal("idle transport not closed")
	}
}

func TestProxyCapturedMetadataReplacementAndZIP(t *testing.T) {
	payload := bytes.Repeat([]byte("checked-data"), 10000)
	zipData := zipFixture(t)
	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Host != "unresolvable.invalid" && r.URL.Host != "redirected.invalid" {
			t.Error(r.URL)
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "http://redirected.invalid/file", 302)
			return
		}
		w.Header().Set("ETag", `"same-label"`)
		data := payload
		if r.URL.Path == "/file.zip" {
			data = zipData
		}
		http.ServeContent(w, r, "a.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	}))
	defer proxy.Close()
	a := testApp(t)
	captured := DownloadProxy{"manual", proxy.URL, "", "", "", ""}
	j := &Job{ID: "captured-proxy", URL: "http://unresolvable.invalid/file", Name: "a.bin", Status: "paused", Proxy: captured, ETag: `"same-label"`, Done: 32000, Total: int64(len(payload))}
	a.state.Jobs = []*Job{j}
	a.state.DownloadProxy = DownloadProxy{Mode: "direct"}
	_, part := a.paths(j)
	os.MkdirAll(filepath.Dir(part), 0700)
	os.WriteFile(part, payload[:32000], 0600)
	r := httptest.NewRequest("GET", "http://"+a.host+"/metadata", nil)
	w := httptest.NewRecorder()
	a.metadata(w, r, j.ID)
	if w.Code != 200 || hits.Load() == 0 {
		t.Fatal("metadata proxy", w.Code, hits.Load())
	}
	before := hits.Load()
	if e := a.replaceDownloadAddress(context.Background(), j.ID, "http://unresolvable.invalid/redirect"); e != nil {
		t.Fatal(e)
	}
	if hits.Load()-before != 4 {
		t.Fatal("replacement proxy", hits.Load()-before)
	}
	before = hits.Load()
	p, e := previewRemoteZIP(context.Background(), "http://unresolvable.invalid/file.zip", "", "", captured)
	if e != nil || len(p.Entries) != 3 || hits.Load()-before != 3 {
		t.Fatal("zip proxy", e, hits.Load()-before)
	}
	j.URL = "http://unresolvable.invalid/file.zip"
	j.Status = "pending"
	before = hits.Load()
	response := repairRequest(t, a, "zip-preview", map[string]interface{}{"ID": j.ID})
	if response.Code != 200 || hits.Load()-before != 3 || j.Status != "pending" {
		t.Fatal("zip route captured proxy", response.Code, response.Body.String(), hits.Load()-before)
	}
}

func TestProxyJobFailuresPreservePartial(t *testing.T) {
	var origin atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { origin.Add(1); w.Write([]byte("must not be reached")) }))
	defer s.Close()
	for _, status := range []int{407, 502} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
			defer proxy.Close()
			a := testApp(t)
			a.state.MaxConnections = 1
			j := &Job{ID: "failed", URL: s.URL, Name: "fail.bin", Status: "downloading", Running: true, Folder: t.TempDir(), Proxy: DownloadProxy{"manual", proxy.URL, "", "", "", ""}, Done: 7, Total: 20, ETag: `"v1"`}
			a.state.Jobs = []*Job{j}
			_, part := a.paths(j)
			os.WriteFile(part, []byte("partial"), 0600)
			a.download(context.Background(), j)
			got, _ := os.ReadFile(part)
			if j.Status != "error" || j.Error == "" || string(got) != "partial" || origin.Load() != 0 {
				t.Fatal(j.Status, j.Error, string(got), origin.Load())
			}
		})
	}
}
func TestProxyDirectJobActual(t *testing.T) {
	payload := bytes.Repeat([]byte("direct"), 10000)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "direct.bin", time.Time{}, bytes.NewReader(payload))
	}))
	defer s.Close()
	a := testApp(t)
	a.state.MaxConnections = 1
	j := &Job{ID: "direct", URL: s.URL, Name: "direct.bin", Folder: t.TempDir(), Status: "downloading", Running: true, Proxy: DownloadProxy{Mode: "direct"}}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	p, _ := a.paths(j)
	b, _ := os.ReadFile(p)
	if j.Status != "complete" || !bytes.Equal(b, payload) {
		t.Fatal(j.Status, j.Error)
	}
}

func TestProxyEnvironmentSOCKSRefusedAndAllProxyIgnored(t *testing.T) {
	if mode := os.Getenv("SAIL_ENV_SOCKS_CHILD"); mode != "" {
		c := transferClientForProxy(DownloadProxy{})
		defer c.CloseIdleConnections()
		req, _ := http.NewRequest("GET", "http://proxy-origin.invalid/file", nil)
		tr := c.Transport.(*http.Transport)
		u, e := tr.Proxy(req)
		if mode == "socks" {
			if e == nil || u != nil {
				t.Fatal("environment SOCKS was not refused", u, e)
			}
		} else if e != nil || u != nil {
			t.Fatal("ALL_PROXY unexpectedly used", u, e)
		}
		return
	}
	for _, mode := range []string{"socks", "all"} {
		env := []string{}
		for _, v := range os.Environ() {
			k, _, _ := strings.Cut(v, "=")
			switch strings.ToUpper(k) {
			case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "SAIL_ENV_SOCKS_CHILD", "REQUEST_METHOD":
				continue
			}
			env = append(env, v)
		}
		env = append(env, "SAIL_ENV_SOCKS_CHILD="+mode, "ALL_PROXY=socks5://127.0.0.1:9")
		if mode == "socks" {
			env = append(env, "HTTP_PROXY=socks5://127.0.0.1:9")
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestProxyEnvironmentSOCKSRefusedAndAllProxyIgnored$")
		cmd.Env = env
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(mode, e, string(out))
		}
	}
}
