//go:build darwin

package main

import (
	"bytes"
	"testing"
)

func TestBringPlayerToFrontEmitsOnMacHost(t *testing.T) {
	var buf bytes.Buffer
	old := hostOut
	hostOut = &buf
	defer func() { hostOut = old }()
	t.Setenv("SAIL_HOST", "")
	bringPlayerToFront(4321)
	if buf.Len() != 0 {
		t.Fatalf("bare engine emitted %q", buf.String())
	}
	t.Setenv("SAIL_HOST", "mac")
	bringPlayerToFront(0)
	if buf.Len() != 0 {
		t.Fatalf("no pid emitted %q", buf.String())
	}
	bringPlayerToFront(4321)
	if buf.String() != "@sail-host {\"op\":\"front\",\"pid\":4321}\n" {
		t.Fatalf("got %q", buf.String())
	}
}
