package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
)

// Conservative initial direct-only policy. An arbitrary HTTP/SOCKS proxy can
// resolve a target privately, so proxy-mode crawling requires a separate gate.
func publicGrabberAddress(addr netip.Addr) bool {
	if !addr.IsValid() || addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() {
		return false
	}
	blocked := []string{"0.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20"}
	if addr.Is6() && !netip.MustParsePrefix("2000::/3").Contains(addr) {
		return false
	}
	for _, raw := range blocked {
		if netip.MustParsePrefix(raw).Contains(addr) {
			return false
		}
	}
	return true
}

// Resolve all answers, fail closed if any answer is non-public, then return
// numeric endpoints. The future transport must dial one of these exact IPs,
// not ask a second resolver, while retaining the original HTTP Host/TLS name.
func resolveGrabberEndpoints(ctx context.Context, host, port string, lookup func(context.Context, string) ([]netip.Addr, error)) ([]string, error) {
	bad := errors.New("Grabber target is not an approved public address")
	n, e := strconv.Atoi(port)
	if e != nil || n < 1 || n > 65535 {
		return nil, bad
	}
	addresses, e := lookup(ctx, host)
	if e != nil || len(addresses) == 0 || len(addresses) > 16 {
		return nil, bad
	}
	out := make([]string, 0, len(addresses))
	seen := map[netip.Addr]bool{}
	for _, address := range addresses {
		if !publicGrabberAddress(address) {
			return nil, bad
		}
		address = address.Unmap()
		if !seen[address] {
			out = append(out, net.JoinHostPort(address.String(), strconv.Itoa(n)))
			seen[address] = true
		}
	}
	return out, nil
}
