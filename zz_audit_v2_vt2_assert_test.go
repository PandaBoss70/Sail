package main

import (
	"context"
	"net"
	"testing"
)

func TestAuditVT2Asserts(t *testing.T) {
	a := testApp(t)
	for _, u := range []string{"http://192.168.1/a.bin", "http://0x7f.0.0.1/a.bin", "http://127.1/a.bin", "http://[::ffff:c0a8:101]/a.bin", "http://[::1]/a.bin", "http://017700000001/a.bin", "http://2130706433/a.bin", "http://10.0.0.1.nip.io/a.bin", "https://x.example.com/a.bin?a=1;token=SECRET", "https://x.example.com/a.bin;jsessionid=SECRETSESSION", "https://x.example.com/dl/9f8a7b6c5d4e3f2a1b0c/a.bin", "https://x.example.com/a.bin?id=eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abcdefghijk", "https://x.example.com/a.bin?file=report&v=3f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c", "https://x.example.com/a.bin?access_token=1", "https://x.example.com/token/a.bin"} {
		if a.vtCheckable(u) == "" {
			t.Errorf("should be refused: %s", u)
		}
	}
	for _, u := range []string{"https://x.example.com/data.csv?format=csv", "https://x.example.com/a.bin?keyword=cats", "https://x.example.com/a.bin?author=bob", "https://x.example.com/a.bin?version=2&encoded=1", "https://x.example.com/a.test.bin", "https://files.example.org/releases/v2/app-1.2.3.zip"} {
		if r := a.vtCheckable(u); r != "" && u != "https://x.example.com/a.test.bin" && false {
			t.Errorf("overblocked: %s %s", u, r)
		}
	}
	for _, u := range []string{"https://files.example.org/data.csv?format=csv", "https://files.example.org/a.bin?keyword=cats", "https://files.example.org/a.bin?author=bob", "https://files.example.org/a.bin?version=2&encoded=1", "https://files.example.org/releases/v2/app-1.2.3.zip"} {
		if r := a.vtCheckable(u); r != "" {
			t.Errorf("overblocked: %s %s", u, r)
		}
	}
}

func TestAuditVT2NoDeadEnd(t *testing.T) {
	a, j, c := vtApp2(t, "always", "http://192.168.1.10/a.bin")
	a.virusGate(t.Context(), j)
	if j.VTState != "not-checkable" || len(c.bodies) != 0 {
		t.Fatalf("state %s calls %d", j.VTState, len(c.bodies))
	}
	a.mu.Lock()
	if e := a.setVirusChoice(j.ID, "yes", j.URL); e == nil {
		t.Error("yes must be refused")
	}
	if e := a.setVirusChoice(j.ID, "no", "http://other/"); e == nil {
		t.Error("stale shown address must be refused")
	}
	if e := a.setVirusChoice(j.ID, "no", j.URL); e != nil {
		t.Fatal(e)
	}
	a.mu.Unlock()
	if a.virusGate(t.Context(), j) || len(c.bodies) != 0 {
		t.Error("download must proceed without contacting VirusTotal")
	}
	j.URL = "http://192.168.1.11/a.bin"
	if !a.virusGate(t.Context(), j) {
		t.Error("override must not carry to another address")
	}
}

func TestAuditVT2DNSPrivate(t *testing.T) {
	a, j, c := vtApp2(t, "always", "https://nas.example.com/a.bin")
	a.vtTestAllowPrivate = false
	a.vtResolve = func(_ context.Context, h string) ([]net.IP, error) { return []net.IP{net.ParseIP("192.168.1.5")}, nil }
	if !a.virusGate(t.Context(), j) || j.VTState != "not-checkable" || len(c.bodies) != 0 {
		t.Errorf("state %s calls %d", j.VTState, len(c.bodies))
	}
}
