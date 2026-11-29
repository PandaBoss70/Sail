package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestGrabberActualDialBoundary(t *testing.T) {
	lookups, dials := 0, 0
	lookup := func(context.Context, string) ([]netip.Addr, error) {
		lookups++
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}
	dial := func(_ context.Context, network, address string) (net.Conn, error) {
		dials++
		if address != "8.8.8.8:443" {
			t.Fatal("unresolved dial", address)
		}
		return nil, errors.New("fixture dial")
	}
	tr := grabberGuardedTransport(lookup, dial)
	tr.DialContext(context.Background(), "tcp", "example.test:443")
	if lookups != 1 || dials != 1 {
		t.Fatal(lookups, dials)
	}
	for _, address := range []string{"127.0.0.1:80", "[::ffff:127.0.0.1]:443", "example.test:8080"} {
		tr.DialContext(context.Background(), "tcp", address)
	}
	if dials != 1 {
		t.Fatal("unsafe dial allowed")
	}
	lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("10.0.0.1")}, nil
	}
	tr = grabberGuardedTransport(lookup, dial)
	tr.DialContext(context.Background(), "tcp", "example.test:443")
	if dials != 1 {
		t.Fatal("mixed DNS dialed")
	}
}

func TestGrabberTransportRetainsHostAndTLSNameNoRedirect(t *testing.T) {
	var host, sni string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host = r.Host
		sni = r.TLS.ServerName
		w.Header().Set("Location", "https://other.test/file")
		w.WriteHeader(302)
	}))
	defer server.Close()
	lookups := 0
	lookup := func(context.Context, string) ([]netip.Addr, error) {
		lookups++
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}
	dialer := &net.Dialer{}
	tr := grabberGuardedTransport(lookup, func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "8.8.8.8:443" {
			t.Fatal(address)
		}
		return dialer.DialContext(ctx, network, server.Listener.Addr().String())
	})
	// Fixture certificate does not cover our synthetic name. Its custom verifier
	// checks the server certificate bytes while preserving real TLS ServerName.
	cert := server.Certificate()
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(c tls.ConnectionState) error {
		if c.ServerName != "source.test" || !bytes.Equal(c.PeerCertificates[0].Raw, cert.Raw) {
			return errors.New("fixture certificate mismatch")
		}
		return nil
	}}
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, e := client.Get("https://source.test/file")
	if e != nil {
		t.Fatal(e)
	}
	response.Body.Close()
	tr.CloseIdleConnections()
	if host != "source.test" || sni != "source.test" || response.StatusCode != 302 || lookups != 1 {
		t.Fatal(host, sni, response.StatusCode, lookups)
	}
}
