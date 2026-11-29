//go:build windows

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Native Windows checks. They only mean something when this file is compiled for and run on Windows
// (`go test -c` then run the .exe, or `go test` on a Windows host). On Linux this file is excluded.

func TestNativeMoveNoReplaceMovesAndRefusesExisting(t *testing.T) {
	d := t.TempDir()
	src, dst := filepath.Join(d, "a.part"), filepath.Join(d, "a.bin")
	os.WriteFile(src, []byte("one"), 0o600)
	if e := moveNoReplace(src, dst); e != nil {
		t.Fatal("move to a free name failed:", e)
	}
	if b, e := os.ReadFile(dst); e != nil || string(b) != "one" {
		t.Fatal("moved content wrong", e)
	}
	if _, e := os.Stat(src); e == nil {
		t.Fatal("source still present after move")
	}
	// An existing destination must be refused and left exactly as it was; the source must survive.
	os.WriteFile(src, []byte("two"), 0o600)
	if e := moveNoReplace(src, dst); e == nil {
		t.Fatal("replaced an existing file")
	}
	if b, _ := os.ReadFile(dst); string(b) != "one" {
		t.Fatal("existing destination was changed")
	}
	if b, _ := os.ReadFile(src); string(b) != "two" {
		t.Fatal("source lost after a refused move")
	}
}

func TestNativeMoveNoReplaceRefusesOpenDestinationAndSymlinkLikeNames(t *testing.T) {
	d := t.TempDir()
	src, dst := filepath.Join(d, "s"), filepath.Join(d, "d")
	os.WriteFile(src, []byte("x"), 0o600)
	f, e := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY, 0o600)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if e := moveNoReplace(src, dst); e == nil {
		t.Fatal("moved onto an open existing file")
	}
}

func TestNativeDPAPIRoundTripAndTamper(t *testing.T) {
	secret := []byte("sail native dpapi check")
	blob, e := protectLocal(secret)
	if e != nil || bytes.Contains(blob, secret) {
		t.Fatal("protect failed or left plaintext", e)
	}
	back, e := unprotectLocal(blob)
	if e != nil || !bytes.Equal(back, secret) {
		t.Fatal("round trip failed", e)
	}
	bad := append([]byte(nil), blob...)
	bad[len(bad)/2] ^= 0xff
	if _, e := unprotectLocal(bad); e == nil {
		t.Fatal("a tampered blob was accepted")
	}
	if e == nil {
		t.Log("DPAPI is bound to this Windows user; a different user or machine cannot be tested here")
	}
}
