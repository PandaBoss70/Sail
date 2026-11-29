package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type proxyAuthSeen struct {
	mu      sync.Mutex
	connect []string // Proxy-Authorization on each CONNECT
	plain   []string // Proxy-Authorization on each plain forward
	origin  []string // any Proxy-Authorization or Authorization the origin saw
}

func (s *proxyAuthSeen) add(dst *[]string, v string) {
	s.mu.Lock()
	*dst = append(*dst, v)
	s.mu.Unlock()
}

func authProxy(seen *proxyAuthSeen, want string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("Proxy-Authorization")
		if r.Method == "CONNECT" {
			seen.add(&seen.connect, got)
		} else {
			seen.add(&seen.plain, got)
		}
		if got != want {
			w.Header().Set("Proxy-Authenticate", `Basic realm="p"`)
			w.WriteHeader(407)
			return
		}
		if r.Method != "CONNECT" {
			w.Write([]byte("plain-via-proxy"))
			return
		}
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
}

func TestProxyLoginIsSentOnlyToTheProxy(t *testing.T) {
	seen := &proxyAuthSeen{}
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("Authorization") != "" {
			seen.add(&seen.origin, "leak")
		}
		w.Write([]byte("tls-ok"))
	}))
	defer origin.Close()
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			seen.add(&seen.origin, "leak-direct")
		}
		w.Write([]byte("direct-ok"))
	}))
	defer direct.Close()
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("pu:p-w-1"))
	px := authProxy(seen, want)
	defer px.Close()
	transferTestTLS = origin.Client().Transport.(*http.Transport).TLSClientConfig
	defer func() { transferTestTLS = nil }()
	pol := DownloadProxy{Mode: "manual", URL: px.URL, NoProxy: "127.0.0.1"}
	c := transferClientForProxyAuth(DownloadProxy{Mode: "manual", URL: px.URL}, proxyAuth{HTTPUser: "pu", HTTPPass: "p-w-1"})
	defer c.CloseIdleConnections()
	get := func(c *http.Client, u string) (string, error) {
		res, e := c.Get(u)
		if e != nil {
			return "", e
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return strings.TrimSpace(string(b)) + "|" + res.Status, nil
	}
	if b, e := get(c, origin.URL); e != nil || !strings.HasPrefix(b, "tls-ok") {
		t.Fatal(b, e)
	}
	if b, e := get(c, "http://example.invalid/x"); e != nil || !strings.HasPrefix(b, "plain-via-proxy") {
		t.Fatal(b, e)
	}
	if len(seen.connect) != 1 || seen.connect[0] != want || len(seen.plain) != 1 || seen.plain[0] != want {
		t.Fatal("the proxy must get the login on CONNECT and on plain forwarding", seen.connect, seen.plain)
	}
	// a NoProxy host is reached directly and the proxy login is not sent anywhere
	c2 := transferClientForProxyAuth(pol, proxyAuth{HTTPUser: "pu", HTTPPass: "p-w-1"})
	defer c2.CloseIdleConnections()
	if b, e := get(c2, direct.URL); e != nil || !strings.HasPrefix(b, "direct-ok") {
		t.Fatal(b, e)
	}
	if len(seen.origin) != 0 || len(seen.plain) != 1 {
		t.Fatal("proxy login reached an origin or the proxy for a bypassed host", seen.origin, seen.plain)
	}
	// no login: the proxy says 407 once per request and nothing is retried or invented
	n := len(seen.plain)
	c3 := transferClientForProxy(DownloadProxy{Mode: "manual", URL: px.URL})
	defer c3.CloseIdleConnections()
	if b, e := get(c3, "http://example.invalid/y"); e != nil || !strings.HasSuffix(b, "407 Proxy Authentication Required") {
		t.Fatal(b, e)
	}
	if len(seen.plain) != n+1 || seen.plain[n] != "" {
		t.Fatal("without a login exactly one unauthenticated request is expected", seen.plain)
	}
	// wrong login: one attempt, 407, no loop
	c4 := transferClientForProxyAuth(DownloadProxy{Mode: "manual", URL: px.URL}, proxyAuth{HTTPUser: "pu", HTTPPass: "wrong"})
	defer c4.CloseIdleConnections()
	m := len(seen.plain)
	if b, e := get(c4, "http://example.invalid/z"); e != nil || !strings.HasSuffix(b, "407 Proxy Authentication Required") {
		t.Fatal(b, e)
	}
	if len(seen.plain) != m+1 {
		t.Fatal("a rejected login must be sent once, not retried", len(seen.plain)-m)
	}
	// the separate https proxy gets its own login; the main proxy's login is not used for it
	seen2 := &proxyAuthSeen{}
	want2 := "Basic " + base64.StdEncoding.EncodeToString([]byte("hu:h-w-2"))
	hp := authProxy(seen2, want2)
	defer hp.Close()
	c5 := transferClientForProxyAuth(DownloadProxy{Mode: "manual", URL: px.URL, HTTPSURL: hp.URL}, proxyAuth{HTTPUser: "pu", HTTPPass: "p-w-1", HTTPSUser: "hu", HTTPSPass: "h-w-2"})
	defer c5.CloseIdleConnections()
	k := len(seen.connect)
	if b, e := get(c5, origin.URL); e != nil || !strings.HasPrefix(b, "tls-ok") {
		t.Fatal(b, e)
	}
	if len(seen2.connect) != 1 || seen2.connect[0] != want2 || len(seen.connect) != k {
		t.Fatal("https must use only its own proxy and login", seen2.connect)
	}
}

// fakeSocks5 is a fixture SOCKS5 proxy. With wantUser set it offers only username/password (RFC 1929).
func fakeSocks5(t *testing.T, wantUser, wantPass string, methodsSeen *[][]byte, logins *int32, connects *int32) net.Listener {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var h [2]byte
				if _, e := io.ReadFull(c, h[:]); e != nil {
					return
				}
				m := make([]byte, h[1])
				io.ReadFull(c, m)
				*methodsSeen = append(*methodsSeen, m)
				if wantUser == "" {
					c.Write([]byte{5, 0})
					if string(m) == "\x02" {
						// the client offered only username/password; a no-auth reply must end it before any login bytes
						c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
						var b [1]byte
						if n, _ := c.Read(b[:]); n > 0 {
							atomic.AddInt32(logins, 1)
						}
						return
					}
				} else {
					ok := false
					for _, x := range m {
						ok = ok || x == 2
					}
					if !ok {
						c.Write([]byte{5, 0xff})
						return
					}
					c.Write([]byte{5, 2})
					var v [2]byte
					io.ReadFull(c, v[:])
					u := make([]byte, v[1])
					io.ReadFull(c, u)
					var pl [1]byte
					io.ReadFull(c, pl[:])
					p := make([]byte, pl[0])
					io.ReadFull(c, p)
					atomic.AddInt32(logins, 1)
					if string(u) != wantUser || string(p) != wantPass {
						c.Write([]byte{1, 1})
						return
					}
					c.Write([]byte{1, 0})
				}
				var rq [4]byte
				if _, e := io.ReadFull(c, rq[:]); e != nil {
					return
				}
				var host string
				switch rq[3] {
				case 1:
					var b [4]byte
					io.ReadFull(c, b[:])
					host = net.IP(b[:]).String()
				case 3:
					var l [1]byte
					io.ReadFull(c, l[:])
					b := make([]byte, l[0])
					io.ReadFull(c, b)
					host = string(b)
				default:
					return
				}
				var pb [2]byte
				io.ReadFull(c, pb[:])
				port := int(pb[0])<<8 | int(pb[1])
				atomic.AddInt32(connects, 1)
				target, e := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
				if e != nil {
					c.Write([]byte{5, 4, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				defer target.Close()
				c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				go io.Copy(target, c)
				io.Copy(c, target)
			}(c)
		}
	}()
	return ln
}

func TestSocks5LoginRFC1929(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("via-socks-login")) }))
	defer origin.Close()
	var methods [][]byte
	var logins, connects int32
	ln := fakeSocks5(t, "su", "s-pw-3", &methods, &logins, &connects)
	defer ln.Close()
	pol := DownloadProxy{Mode: "manual", URL: "socks5://" + ln.Addr().String()}
	get := func(a proxyAuth) (string, error) {
		c := transferClientForProxyAuth(pol, a)
		defer c.CloseIdleConnections()
		res, e := c.Get(origin.URL)
		if e != nil {
			return "", e
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b), nil
	}
	if b, e := get(proxyAuth{SOCKSUser: "su", SOCKSPass: "s-pw-3"}); e != nil || b != "via-socks-login" {
		t.Fatal(b, e)
	}
	if atomic.LoadInt32(&logins) != 1 || atomic.LoadInt32(&connects) != 1 || len(methods) != 1 || string(methods[0]) != "\x02" {
		t.Fatal("only username/password must be offered and used once", methods, logins, connects)
	}
	// wrong password: refused, one login attempt, no CONNECT reaches the target
	if _, e := get(proxyAuth{SOCKSUser: "su", SOCKSPass: "nope"}); e == nil || !strings.Contains(e.Error(), "refused the login") {
		t.Fatal("wrong password must fail with the login message:", e)
	}
	if atomic.LoadInt32(&logins) != 2 || atomic.LoadInt32(&connects) != 1 {
		t.Fatal("a rejected login is tried once and reaches nothing", logins, connects)
	}
	// no login offered to a proxy that requires one: method 0 only, proxy says no acceptable method
	if _, e := get(proxyAuth{}); e == nil {
		t.Fatal("must fail without a login")
	}
	if atomic.LoadInt32(&connects) != 1 || string(methods[len(methods)-1]) != "\x00" {
		t.Fatal("without a login only no-auth is offered", methods)
	}
	// a proxy that asks for no login while one is configured: the login is never sent and nothing is silently downgraded
	var m2 [][]byte
	var l2, c2 int32
	open := fakeSocks5(t, "", "", &m2, &l2, &c2)
	defer open.Close()
	pol = DownloadProxy{Mode: "manual", URL: "socks5://" + open.Addr().String()}
	if _, e := get(proxyAuth{SOCKSUser: "su", SOCKSPass: "s-pw-3"}); e == nil || atomic.LoadInt32(&l2) != 0 || atomic.LoadInt32(&c2) != 0 {
		t.Fatal("a proxy that does not take the login method must be refused, not used without it", e, l2, c2)
	}
}

// Preflight: an invalid login is refused with the exact validation error and the proxy is never dialed.
func TestProxyLoginPreflightRefusesBeforeAnyDial(t *testing.T) {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	var accepted int32
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			atomic.AddInt32(&accepted, 1)
			c.Close()
		}
	}()
	for name, l := range map[string][2]string{
		"long user":     {strings.Repeat("u", 256), "p"},
		"long password": {"u", strings.Repeat("p", 256)},
		"pass no user":  {"", "p"},
		"control char":  {"u\r\nX: y", "p"},
	} {
		_, e := dialDownloadSOCKSAuth(context.Background(), ln.Addr().String(), "x.invalid:80", time.Second, l[0], l[1])
		if !errors.Is(e, errProxyLoginInvalid) {
			t.Fatal(name, "must fail validation, got:", e)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if atomic.LoadInt32(&accepted) != 0 {
		t.Fatal("the proxy must not be dialed for an invalid login")
	}
	// HTTP: a colon in the user name, a password without a user and control characters are refused, never reinterpreted
	for name, a := range map[string]proxyAuth{
		"colon user":      {HTTPUser: "a:b", HTTPPass: "p"},
		"pass no user":    {HTTPPass: "p"},
		"https colon":     {HTTPSUser: "a:b", HTTPSPass: "p"},
		"newline pass":    {HTTPUser: "a", HTTPPass: "p\nX: y"},
		"socks long":      {SOCKSUser: strings.Repeat("u", 256)},
		"socks pass only": {SOCKSPass: "p"},
	} {
		c := transferClientForProxyAuth(DownloadProxy{Mode: "manual", URL: "http://" + ln.Addr().String()}, a)
		if _, e := c.Get("http://example.invalid/"); !errors.Is(e, errProxyLoginInvalid) {
			t.Fatal(name, "must fail validation, got:", e)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if atomic.LoadInt32(&accepted) != 0 {
		t.Fatal("the proxy must not be contacted for an invalid HTTP login")
	}
	// the 255-byte boundary is accepted and sent whole
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok255")) }))
	defer origin.Close()
	u255, p255 := strings.Repeat("u", 255), strings.Repeat("p", 255)
	var methods [][]byte
	var logins, connects int32
	sl := fakeSocks5(t, u255, p255, &methods, &logins, &connects)
	defer sl.Close()
	c := transferClientForProxyAuth(DownloadProxy{Mode: "manual", URL: "socks5://" + sl.Addr().String()}, proxyAuth{SOCKSUser: u255, SOCKSPass: p255})
	defer c.CloseIdleConnections()
	res, e := c.Get(origin.URL)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "ok255" || atomic.LoadInt32(&connects) != 1 {
		t.Fatal("255-byte login must be accepted", string(b), connects)
	}
}

// The proxy login is for the proxy alone: a redirect to another origin carries no Proxy-Authorization.
func TestProxyLoginNotCarriedAcrossRedirect(t *testing.T) {
	var leaks int32
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("Authorization") != "" {
			atomic.AddInt32(&leaks, 1)
		}
		w.Write([]byte("second"))
	}))
	defer second.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("Authorization") != "" {
			atomic.AddInt32(&leaks, 1)
		}
		http.Redirect(w, r, second.URL+"/x", 302)
	}))
	defer first.Close()
	var forwarded int32
	seen := &proxyAuthSeen{}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("pu:p-w-1"))
	px := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.add(&seen.plain, r.Header.Get("Proxy-Authorization"))
		atomic.AddInt32(&forwarded, 1)
		// act as a forward proxy: fetch the absolute URL without the proxy header
		rq, _ := http.NewRequest(r.Method, r.URL.String(), nil)
		res, e := http.DefaultTransport.RoundTrip(rq)
		if e != nil {
			w.WriteHeader(502)
			return
		}
		defer res.Body.Close()
		for k, v := range res.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(res.StatusCode)
		io.Copy(w, res.Body)
	}))
	defer px.Close()
	c := transferClientForProxyAuth(DownloadProxy{Mode: "manual", URL: px.URL}, proxyAuth{HTTPUser: "pu", HTTPPass: "p-w-1"})
	c.CheckRedirect = nil
	res, e := c.Get(first.URL)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "second" || atomic.LoadInt32(&forwarded) != 2 || atomic.LoadInt32(&leaks) != 0 {
		t.Fatal(string(b), forwarded, leaks)
	}
	for _, h := range seen.plain {
		if h != want {
			t.Fatal("every hop must go to the proxy with its login, nowhere else", seen.plain)
		}
	}
}

// Cancel while the login exchange is in flight: the dial ends promptly with the context error and the login stays out of it.
func TestSocks5CancelDuringLoginStage(t *testing.T) {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	stalled := make(chan struct{})
	go func() {
		c, e := ln.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		var h [3]byte
		io.ReadFull(c, h[:])
		c.Write([]byte{5, 2})
		var buf [600]byte
		c.Read(buf[:]) // take the login, never answer
		close(stalled)
		time.Sleep(5 * time.Second)
	}()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-stalled; cancel() }()
	start := time.Now()
	_, e = dialDownloadSOCKSAuth(ctx, ln.Addr().String(), "x.invalid:80", 20*time.Second, "su", "very-secret-pw")
	if e == nil || time.Since(start) > 3*time.Second {
		t.Fatal("cancel must end the login stage promptly", e, time.Since(start))
	}
	if strings.Contains(e.Error(), "very-secret-pw") || strings.Contains(e.Error(), "su:") {
		t.Fatal("the error must not carry the login:", e)
	}
}

// No error or printed value built from the login or the transport may show it.
func TestProxyLoginRedaction(t *testing.T) {
	a := proxyAuth{HTTPUser: "uu-user", HTTPPass: "pw-secret-9", HTTPSUser: "hh-user", HTTPSPass: "pw-secret-8", SOCKSUser: "ss-user", SOCKSPass: "pw-secret-7"}
	for _, out := range []string{fmt.Sprint(a), fmt.Sprintf("%v %+v %#v %s", a, a, a, a)} {
		for _, bad := range []string{"uu-user", "pw-secret", "hh-user", "ss-user"} {
			if strings.Contains(out, bad) {
				t.Fatal("printed value shows the login:", out)
			}
		}
	}
	seen := &proxyAuthSeen{}
	px := authProxy(seen, "Basic never")
	defer px.Close()
	for _, pol := range []DownloadProxy{{Mode: "manual", URL: px.URL}} {
		c := transferClientForProxyAuth(pol, a)
		_, e1 := c.Get("http://example.invalid/")
		res, e2 := c.Get("http://example.invalid/")
		if e2 == nil {
			res.Body.Close()
		}
		for _, e := range []error{e1, e2} {
			if e != nil && (strings.Contains(e.Error(), "pw-secret") || strings.Contains(e.Error(), "uu-user")) {
				t.Fatal("error shows the login:", e)
			}
		}
	}
	// a CONNECT that the proxy rejects with 407 also keeps the login out of the error
	c := transferClientForProxyAuth(DownloadProxy{Mode: "manual", URL: px.URL}, a)
	_, e := c.Get("https://example.invalid/")
	if e == nil || strings.Contains(e.Error(), "pw-secret") || strings.Contains(e.Error(), "uu-user") {
		t.Fatal("CONNECT 407 error must exist and not show the login:", e)
	}
}
