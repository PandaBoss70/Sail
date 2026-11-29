package main

import (
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestStallBodyTimesOutAndPassesNormalReads(t *testing.T) {
	good := newStallBody(io.NopCloser(strings.NewReader("hello")))
	b, e := io.ReadAll(good)
	if e != nil || string(b) != "hello" {
		t.Fatal(e, string(b))
	}
	pr, pw := io.Pipe()
	s := newStallBody(pr)
	s.limit = 80 * time.Millisecond
	defer pw.Close()
	start := time.Now()
	_, e = s.Read(make([]byte, 8))
	var ne net.Error
	if !errors.As(e, &ne) || !ne.Timeout() || !retryableTransferError(e) {
		t.Fatalf("a stall must be a retryable timeout, got %v", e)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("stall was not cut off")
	}
}
