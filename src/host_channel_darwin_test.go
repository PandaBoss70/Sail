//go:build darwin

package main

import (
	"bytes"
	"net"
	"net/http"
	"strings"
	"sync"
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

// The host's status menu lists hidden progress windows by title, so a progress title names the job's file.
func TestOpenAuxWindowProgressTitleNamesFileOnMacHost(t *testing.T) {
	t.Setenv("SAIL_HOST", "mac")
	var buf bytes.Buffer
	old := hostOut
	hostOut = &buf
	defer func() { hostOut = old }()
	a := testApp(t)
	a.desktop = true
	a.state.Jobs = []*Job{{ID: "id1", Name: "report.pdf"}}
	if e := a.openAuxWindow("progress", "id1"); e != nil {
		t.Fatal(e)
	}
	want := `"title":"` + auxWindowTitle(a.dir, "progress") + ` — report.pdf"`
	if !strings.Contains(buf.String(), want) {
		t.Fatalf("got %q, want title %q", buf.String(), want)
	}
	buf.Reset()
	if e := a.openAuxWindow("progress", "missing"); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(buf.String(), `"title":"`+auxWindowTitle(a.dir, "progress")+`"`) {
		t.Fatalf("job without a name: got %q", buf.String())
	}
	buf.Reset()
	if e := a.openAuxWindow("complete", "id1"); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(buf.String(), "report.pdf") {
		t.Fatalf("only progress titles name the file: got %q", buf.String())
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

// A link from the host opens the Add torrent window through the host, like a link given at start on Windows.
func TestHostLinkOpensAddTorrentWindowOnMacHost(t *testing.T) {
	t.Setenv("SAIL_HOST", "mac")
	var buf safeBuffer
	old := hostOut
	hostOut = &buf
	defer func() { hostOut = old }()
	a := testApp(t)
	a.desktop = true
	hostReadLoop(strings.NewReader(`link {"url":"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"}`+"\n"), appHostInput{a})
	// The host sends links only after "ready", so there is no start-up wait.
	deadline := time.Now().Add(700 * time.Millisecond)
	for time.Now().Before(deadline) && !strings.Contains(buf.String(), `"kind":"torrentadd"`) {
		time.Sleep(50 * time.Millisecond)
	}
	if s := buf.String(); !strings.Contains(s, `"op":"open"`) || !strings.Contains(s, `"kind":"torrentadd"`) || !strings.Contains(s, "#torrentadd=") {
		t.Fatalf("got %q", s)
	}
}

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *safeBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }
