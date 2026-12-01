//go:build darwin

package main

import (
	"bytes"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOpenAuxWindowEmitsOnMacHost(t *testing.T) {
	t.Setenv("SAIL_HOST", "mac")
	var buf bytes.Buffer
	old := hostOut
	hostOut = &buf
	defer func() { hostOut = old }()
	a := testApp(t)
	a.desktop = true
	if e := a.openAuxWindow("progress", "id1"); e != nil {
		t.Fatal(e)
	}
	s := buf.String()
	if !strings.HasPrefix(s, "@sail-host ") || !strings.Contains(s, `"op":"open"`) || !strings.Contains(s, `"kind":"progress"`) || !strings.Contains(s, `#progress=id1"`) {
		t.Fatalf("got %q", s)
	}
	if e := a.openAuxWindow("bogus", "x"); e == nil {
		t.Fatal("invalid kind accepted")
	}
}

func TestMacHostQuitOnStdinEOF(t *testing.T) {
	var buf bytes.Buffer
	old := hostOut
	hostOut = &buf
	defer func() { hostOut = old }()
	a := testApp(t)
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	srv := &http.Server{Handler: http.NotFoundHandler()}
	done := make(chan struct{})
	go func() {
		a.runMacHost(srv, ln, "http://127.0.0.1:1/t/", strings.NewReader(""))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("runMacHost did not return")
	}
	a.mu.Lock()
	closing := a.closing
	a.mu.Unlock()
	if !closing {
		t.Fatal("not closing")
	}
	if !strings.Contains(buf.String(), `"op":"ready"`) {
		t.Fatalf("no ready: %q", buf.String())
	}
}
