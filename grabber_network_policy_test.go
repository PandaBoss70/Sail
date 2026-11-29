package main

import (
	"context"
	"net/netip"
	"testing"
)

func TestGrabberPublicAddressPolicy(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "::1", "::ffff:127.0.0.1", "10.0.0.1", "172.16.1.1", "192.168.1.1", "100.64.0.1", "169.254.169.254", "192.0.2.1", "198.18.0.1", "224.0.0.1", "0.0.0.0", "240.0.0.1", "fc00::1", "fe80::1", "2001:db8::1", "2002:7f00:1::", "64:ff9b::7f00:1"} {
		if publicGrabberAddress(netip.MustParseAddr(raw)) {
			t.Fatal("nonpublic address accepted", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"} {
		if !publicGrabberAddress(netip.MustParseAddr(raw)) {
			t.Fatal("public refused", raw)
		}
	}
}
func TestGrabberResolverPinsAnswersAndRejectsMixed(t *testing.T) {
	lookup := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("127.0.0.1")}, nil
	}
	if _, e := resolveGrabberEndpoints(context.Background(), "example.test", "443", lookup); e == nil {
		t.Fatal("mixed private answer accepted")
	}
	lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}
	v, e := resolveGrabberEndpoints(context.Background(), "example.test", "443", lookup)
	if e != nil || len(v) != 1 || v[0] != "8.8.8.8:443" {
		t.Fatal(v, e)
	}
}
