package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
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

type fakeHostInput struct {
	links  []torrentLink
	states [][2]string
}

func (f *fakeHostInput) Link(l torrentLink) { f.links = append(f.links, l) }
func (f *fakeHostInput) AssocState(magnet, torrent string) {
	f.states = append(f.states, [2]string{magnet, torrent})
}

func TestHostReadLoopDispatch(t *testing.T) {
	dir := t.TempDir()
	tp := filepath.Join(dir, "a.torrent")
	os.WriteFile(tp, []byte("d4:infod4:name1:aee"), 0600)
	pathJSON, _ := json.Marshal(map[string]string{"path": tp})
	mag := "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"
	in := "garbage line\n" +
		`link {"url":"` + mag + `"}` + "\n" +
		"link " + string(pathJSON) + "\n" +
		`link {"url":"https://example.com/x"}` + "\n" + // not a magnet: ignored
		`link {"path":"relative.torrent"}` + "\n" + // not an absolute .torrent file: ignored
		`link {not json` + "\n" +
		`assoc-state {"magnet":"sail","torrent":"other"}` + "\n" +
		`assoc-state {"magnet":"bogus","torrent":"sail"}` + "\n" + // unknown value: ignored
		"quit\n" +
		`link {"url":"` + mag + `"}` + "\n" // after quit: not read
	f := &fakeHostInput{}
	if got := hostReadLoop(strings.NewReader(in), f); got != "quit" {
		t.Fatalf("got %q", got)
	}
	if len(f.links) != 2 || f.links[0].Magnet != mag || f.links[1].TorrentB64 != base64.StdEncoding.EncodeToString([]byte("d4:infod4:name1:aee")) {
		t.Fatalf("links %+v", f.links)
	}
	if len(f.states) != 1 || f.states[0] != [2]string{"sail", "other"} {
		t.Fatalf("states %+v", f.states)
	}
}

func TestHostReadLoopEOF(t *testing.T) {
	for in, want := range map[string]string{"noise\nquit\n": "quit", "": "eof", "noise\n": "eof", "quit": "quit", "  quit  \n": "quit"} {
		if got := hostReadLoop(strings.NewReader(in), &fakeHostInput{}); got != want {
			t.Fatalf("%q: %q want %q", in, got, want)
		}
	}
	// A very long line does not end the engine.
	long := "link {\"url\":\"" + strings.Repeat("x", 200000) + "\"}\nquit\n"
	if got := hostReadLoop(strings.NewReader(long), &fakeHostInput{}); got != "quit" {
		t.Fatalf("long line: %q", got)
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
