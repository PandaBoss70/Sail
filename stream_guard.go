package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// streamGuardTestAllowLoopback lets tests reach a fixture server on 127.0.0.1. It is false in production.
var streamGuardTestAllowLoopback bool

// streamGuardTestOnlyPort narrows that allowance to one port, and streamGuardTestSeen observes each destination the
// guard is asked for. Both are test seams, empty in production.
var streamGuardTestOnlyPort string
var streamGuardTestSeen func(hostport string)

// streamGuardTestHosts maps made-up host names to 127.0.0.1 inside the guard's own resolver (tests only).
var streamGuardTestHosts map[string]bool

// streamGuard is a loopback-only forward proxy that one stream job's external tool uses for every request it makes:
// playlists, segments, keys and every redirect hop. It resolves the destination itself, refuses any destination that
// is not an approved public address (the Grabber policy) and dials the numeric address it checked, so a manifest that
// points at a private, loopback or link-local host cannot reach it. It adds no login and keeps no log.
type streamGuard struct {
	allow string // the one loopback address (the job's own gateway) the tool may reach directly
	ln    net.Listener
	srv   *http.Server
	wg    sync.WaitGroup
	once  sync.Once
}

var errStreamGuardTarget = errors.New("blocked: not an approved public address")

func streamGuardLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if streamGuardTestAllowLoopback {
		if a, e := netip.ParseAddr(host); e == nil && a.IsLoopback() {
			return []netip.Addr{a}, nil
		}
		if streamGuardTestHosts[host] {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		}
		if host == "localhost" {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		}
	}
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// guardedDial resolves host, checks every answer and dials one checked address.
func guardedDial(ctx context.Context, hostport string) (net.Conn, error) {
	host, port, e := net.SplitHostPort(hostport)
	if e != nil {
		return nil, errStreamGuardTarget
	}
	var endpoints []string
	if streamGuardTestSeen != nil {
		streamGuardTestSeen(hostport)
	}
	if streamGuardTestAllowLoopback && (streamGuardTestOnlyPort == "" || streamGuardTestOnlyPort == port) {
		addrs, e := streamGuardLookup(ctx, host)
		if e != nil || len(addrs) == 0 {
			return nil, errStreamGuardTarget
		}
		for _, a := range addrs {
			if a.IsLoopback() {
				endpoints = append(endpoints, net.JoinHostPort(a.String(), port))
			}
		}
	}
	if len(endpoints) == 0 {
		endpoints, e = resolveGrabberEndpoints(ctx, host, port, streamGuardLookup)
		if e != nil {
			return nil, errStreamGuardTarget
		}
	}
	d := net.Dialer{Timeout: 20 * time.Second}
	var last error
	for _, ep := range endpoints {
		c, e := d.DialContext(ctx, "tcp", ep)
		if e == nil {
			return c, nil
		}
		last = e
	}
	return nil, last
}

func (g *streamGuard) dial(ctx context.Context, hostport string) (net.Conn, error) {
	if g.allow != "" && hostport == g.allow {
		return (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", g.allow)
	}
	return guardedDial(ctx, hostport)
}

func startStreamGuard(allow string) (*streamGuard, error) {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	g := &streamGuard{ln: ln, allow: allow}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) { return g.dial(ctx, addr) }, Proxy: nil, DisableCompression: true, ResponseHeaderTimeout: 100 * time.Second}
	g.srv = &http.Server{ReadHeaderTimeout: 20 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			g.connect(w, r)
			return
		}
		u := r.URL
		if !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
			http.Error(w, "blocked", http.StatusForbidden)
			return
		}
		out := r.Clone(r.Context())
		out.RequestURI = ""
		for _, h := range []string{"Proxy-Connection", "Proxy-Authorization", "Connection", "Keep-Alive", "Te", "Trailer", "Upgrade"} {
			out.Header.Del(h)
		}
		resp, e := tr.RoundTrip(out)
		if e != nil {
			http.Error(w, "blocked or unreachable", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			for _, x := range v {
				w.Header().Add(k, x)
			}
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	})}
	g.wg.Add(1)
	go func() { defer g.wg.Done(); g.srv.Serve(ln) }()
	return g, nil
}

func (g *streamGuard) connect(w http.ResponseWriter, r *http.Request) {
	dst, e := g.dial(r.Context(), r.Host)
	if e != nil {
		http.Error(w, "blocked", http.StatusForbidden)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		dst.Close()
		http.Error(w, "unsupported", http.StatusInternalServerError)
		return
	}
	src, _, e := hj.Hijack()
	if e != nil {
		dst.Close()
		return
	}
	src.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
	go func() { io.Copy(dst, src); dst.Close() }()
	io.Copy(src, dst)
	src.Close()
}

func (g *streamGuard) URL() string { return "http://" + g.ln.Addr().String() }

func (g *streamGuard) Close() {
	g.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		g.srv.Shutdown(ctx)
		g.srv.Close()
		g.ln.Close()
	})
}

// guardedHTTPClient is used for Sail's own playlist check, with the same destination policy and no redirects to
// anywhere the guard would refuse (each hop dials through guardedDial).
func guardedHTTPClient() *http.Client {
	return &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) { return guardedDial(ctx, addr) }}, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 || (req.URL.Scheme != "http" && req.URL.Scheme != "https") || strings.TrimSpace(req.URL.Host) == "" {
			return errors.New("redirect refused")
		}
		return nil
	}}
}
