package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

func TestHostEmitFormat(t *testing.T) {
	var buf bytes.Buffer
	in := hostMessage{Op: "open", Kind: "progress", URL: "http://127.0.0.1:1/t/#progress=a", Title: "Sail · Download progress"}
	if e := hostEmit(&buf, in); e != nil {
		t.Fatal(e)
	}
	s := buf.String()
	if !strings.HasPrefix(s, "@sail-host ") || !strings.HasSuffix(s, "\n") || strings.Count(s, "\n") != 1 {
		t.Fatalf("bad line %q", s)
	}
	var out hostMessage
	if e := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(s, "@sail-host "), "\n")), &out); e != nil {
		t.Fatal(e)
	}
	if out != in {
		t.Fatalf("%+v != %+v", out, in)
	}
	buf.Reset()
	hostEmit(&buf, hostMessage{Op: "raise"})
	if buf.String() != "@sail-host {\"op\":\"raise\"}\n" {
		t.Fatalf("omitempty: %q", buf.String())
	}
}

func TestHostEmitConcurrentLinesDoNotInterleave(t *testing.T) {
	var buf bytes.Buffer
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hostEmit(&buf, hostMessage{Op: "notify", Title: strings.Repeat("t", 500), Body: strings.Repeat("b", 500)})
		}()
	}
	wg.Wait()
	n := 0
	sc := bufio.NewScanner(&buf)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "@sail-host ") {
			t.Fatalf("bad prefix %q", line)
		}
		var m hostMessage
		if e := json.Unmarshal([]byte(strings.TrimPrefix(line, "@sail-host ")), &m); e != nil || m.Op != "notify" {
			t.Fatalf("bad line %v", e)
		}
		n++
	}
	if n != 50 {
		t.Fatalf("lines %d", n)
	}
}

func TestHostWaitQuit(t *testing.T) {
	for in, want := range map[string]string{"noise\nquit\n": "quit", "": "eof", "noise\n": "eof", "quit": "quit"} {
		if got := hostWaitQuit(strings.NewReader(in)); got != want {
			t.Fatalf("%q: %q want %q", in, got, want)
		}
	}
}

func TestAuxWindowTitle(t *testing.T) {
	d := t.TempDir()
	for kind, want := range map[string]string{
		"main":         nativeText(d, "Sail Downloads"),
		"preflight":    "Sail · " + nativeText(d, "Review download"),
		"complete":     "Sail · " + nativeText(d, "Download complete"),
		"playlistdone": "Sail · " + nativeText(d, "Playlist finished"),
		"progress":     "Sail · " + nativeText(d, "Download progress"),
		"quality":      "Sail · " + nativeText(d, "Video "),
		"torrentadd":   "Sail · " + nativeText(d, "Add torrent"),
	} {
		if got := auxWindowTitle(d, kind); got != want {
			t.Fatalf("%s: %q want %q", kind, got, want)
		}
	}
}
