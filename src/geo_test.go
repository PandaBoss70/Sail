package main

import (
	"net"
	"testing"
)

func TestCountryOf(t *testing.T) {
	cases := map[string]string{"8.8.8.8": "us", "10.0.0.4": "", "127.0.0.1": "", "not an ip": ""}
	for ip, want := range cases {
		if got := countryOf(ip); got != want {
			t.Fatalf("%s: got %q want %q", ip, got, want)
		}
	}
	if countryOf("41.33.8.120") == "" {
		t.Fatal("expected a country for a public Egyptian range")
	}
	if got := countryOf("2a00:1450:4001:81b::200e"); got == "" {
		t.Fatal("IPv6 lookup empty")
	}
	loadGeo()
	if len(geo.flags) < 200 || geo.flags["de"] == "" {
		t.Fatal("flags missing")
	}
}

type fakePeerAddr string

func (f fakePeerAddr) String() string { return string(f) }

func TestPeerHostPortHandlesUTPStyleAddresses(t *testing.T) {
	for _, c := range []struct {
		a    interface{ String() string }
		h    string
		port int
	}{
		{fakePeerAddr("8.8.8.8:6881"), "8.8.8.8", 6881},
		{fakePeerAddr("[2001:4860:4860::8888]:51413"), "2001:4860:4860::8888", 51413},
		{&net.TCPAddr{IP: net.ParseIP("1.1.1.1"), Port: 5}, "1.1.1.1", 5},
		{&net.UDPAddr{IP: net.ParseIP("1.1.1.1"), Port: 7}, "1.1.1.1", 7},
		{nil, "", 0},
	} {
		h, p := peerHostPort(c.a)
		if h != c.h || p != c.port {
			t.Fatalf("%v: got %q %d", c.a, h, p)
		}
	}
}
