package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// Direct-only transport. No cookies/proxy/redirect/retry/browser fallback. All
// resolved answers are checked at dial time, then exact numeric IP is dialed.
// TLS still verifies the original URL hostname through net/http.
func grabberGuardedTransport(lookup func(context.Context, string) ([]netip.Addr, error), dial func(context.Context, string, string) (net.Conn, error)) *http.Transport {
	return &http.Transport{Proxy: nil, DisableCompression: true, DisableKeepAlives: true, MaxConnsPerHost: 1, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 10 * time.Second, MaxResponseHeaderBytes: 32768, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" && network != "tcp4" && network != "tcp6" {
			return nil, errors.New("Grabber network is not supported")
		}
		host, port, e := net.SplitHostPort(address)
		if e != nil {
			return nil, errors.New("Grabber target is invalid")
		}
		// Restrict initial crawl to ordinary web ports. Scope preview must state it.
		if port != "80" && port != "443" {
			return nil, errors.New("Grabber supports standard web ports only")
		}
		var addresses []string
		if literal, e := netip.ParseAddr(host); e == nil {
			if !publicGrabberAddress(literal) {
				return nil, errors.New("Grabber target is not an approved public address")
			}
			addresses = []string{net.JoinHostPort(literal.Unmap().String(), port)}
		} else {
			addresses, e = resolveGrabberEndpoints(ctx, host, port, lookup)
			if e != nil {
				return nil, e
			}
		}
		// One bounded dial, no hidden multi-answer retries. A caller can explicitly
		// retry the crawl later; no destination substitution after policy review.
		if len(addresses) == 0 {
			return nil, errors.New("Grabber target is invalid")
		}
		return dial(ctx, network, addresses[0])
	}}
}

type sailGuardedGrabberClient struct{ client *http.Client }

func newGuardedGrabberClient() *sailGuardedGrabberClient {
	resolver := &net.Resolver{}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	return &sailGuardedGrabberClient{client: &http.Client{Timeout: 15 * time.Second, Transport: grabberGuardedTransport(func(ctx context.Context, host string) ([]netip.Addr, error) {
		return resolver.LookupNetIP(ctx, "ip", host)
	}, dialer.DialContext), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
