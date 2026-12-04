package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
)

// The macOS host app runs this program as a headless child process. The program tells the host what to show with
// one line per message on stdout, "@sail-host " followed by JSON. The host ends the program by writing "quit" on stdin.

const hostPrefix = "@sail-host "

// hostExitAlreadyRunning is the exit status of an engine started by the host while another engine holds the same data
// folder (see singleInstanceIn in instance_darwin.go). It is sent before "ready", so the host never shows a window. The
// host (EngineProcess.alreadyRunningExitCode in src/mac/Sources/EngineProcess.swift) treats it as a quiet quit, not as
// "Sail stopped unexpectedly". Any other non-zero status (1 from log.Fatal, 2 from a panic) is a failure.
const hostExitAlreadyRunning = 64

// errAlreadyRunning is what singleInstanceIn returns when another engine holds the data folder; the text is the one the
// Windows mutex reports.
var errAlreadyRunning = errors.New("Sail is already running. Use its existing window, or close it before restarting.")

// macHost reports whether the macOS host app started this process.
func macHost() bool { return runtime.GOOS == "darwin" && os.Getenv("SAIL_HOST") == "mac" }

type hostMessage struct {
	Op    string `json:"op"`
	URL   string `json:"url,omitempty"`
	Kind  string `json:"kind,omitempty"`
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
	On    *bool  `json:"on,omitempty"`
	PID   int    `json:"pid,omitempty"`
}

var (
	hostOut io.Writer = os.Stdout
	hostMu  sync.Mutex
)

// hostEmit writes one message as a single line. Lines from different goroutines never interleave.
func hostEmit(w io.Writer, m hostMessage) error {
	b, e := json.Marshal(m)
	if e != nil {
		return e
	}
	line := append([]byte(hostPrefix), b...)
	line = append(line, '\n')
	hostMu.Lock()
	defer hostMu.Unlock()
	_, e = w.Write(line)
	return e
}

// hostInput receives what the host app sends on stdin.
type hostInput interface {
	Link(l torrentLink)
	AssocState(magnet, torrent string)
}

const hostMaxLine = 1 << 20

// hostReadLine reads one line. A line longer than hostMaxLine is read to its end and given back as too long.
func hostReadLine(br *bufio.Reader) (line string, tooLong bool, err error) {
	var b []byte
	for {
		part, e := br.ReadSlice('\n')
		if !tooLong {
			if len(b)+len(part) > hostMaxLine {
				tooLong, b = true, nil
			} else {
				b = append(b, part...)
			}
		}
		if e == bufio.ErrBufferFull {
			continue
		}
		return string(b), tooLong, e
	}
}

// hostReadLoop hands each line from the host to h until a line "quit" arrives ("quit") or the input ends or fails
// ("eof"). Lines it does not understand are skipped.
func hostReadLoop(r io.Reader, h hostInput) string {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, tooLong, e := hostReadLine(br)
		if !tooLong {
			if hostDispatch(strings.TrimSpace(line), h) {
				return "quit"
			}
		}
		if e != nil {
			return "eof"
		}
	}
}

func hostAssocValue(v string) bool { return v == "sail" || v == "other" || v == "none" }

// hostDispatch handles one line and reports whether it was "quit".
func hostDispatch(line string, h hostInput) bool {
	cmd, rest, _ := strings.Cut(line, " ")
	switch cmd {
	case "quit":
		return rest == ""
	case "link":
		var m struct{ URL, Path string }
		if json.Unmarshal([]byte(rest), &m) != nil || (m.URL == "") == (m.Path == "") {
			return false
		}
		arg := m.Path
		if m.URL != "" {
			if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(m.URL)), "magnet:?") {
				return false
			}
			arg = m.URL
		}
		if l := torrentLinkFromArgs([]string{"", arg}); l != nil {
			h.Link(*l)
		}
	case "assoc-state":
		var m struct{ Magnet, Torrent string }
		if json.Unmarshal([]byte(rest), &m) == nil && hostAssocValue(m.Magnet) && hostAssocValue(m.Torrent) {
			h.AssocState(m.Magnet, m.Torrent)
		}
	}
	return false
}

// hostAssocReport keeps the host's last report of who opens magnet links and .torrent files (set on macOS).
var hostAssocReport = func(magnet, torrent string) {}

// appHostInput passes the host's lines to the app.
type appHostInput struct{ a *App }

// Link opens the Add torrent window the same way as a link Sail was started with, but at once: the host sends links
// only after "ready". queueTorrentAdd takes the locks it needs; the read loop holds none.
func (h appHostInput) Link(l torrentLink) {
	sailLogC("APP", "macOS host: link received (magnet %v)", l.Magnet != "")
	go h.a.queueTorrentAdd(l.Magnet, l.TorrentB64, true)
}

func (h appHostInput) AssocState(magnet, torrent string) {
	sailLogC("APP", "macOS host: magnet links open with %s, .torrent files with %s", magnet, torrent)
	hostAssocReport(magnet, torrent)
}

// auxWindowTitle is the window title for a kind of window: "main", "preflight", "complete", "playlistdone",
// "progress", "quality" or "torrentadd".
func auxWindowTitle(dir, kind string) string {
	switch kind {
	case "preflight":
		return "Sail · " + nativeText(dir, "Review download")
	case "complete":
		return "Sail · " + nativeText(dir, "Download complete")
	case "playlistdone":
		return "Sail · " + nativeText(dir, "Playlist finished")
	case "progress":
		return "Sail · " + nativeText(dir, "Download progress")
	case "quality":
		return "Sail · " + nativeText(dir, "Video ")
	case "torrentadd":
		return "Sail · " + nativeText(dir, "Add torrent")
	}
	return nativeText(dir, "Sail Downloads")
}

// runMacHost serves the app, tells the host the address and waits for the host to end it. The caller returns after it.
func (a *App) runMacHost(srv *http.Server, ln net.Listener, address string, in io.Reader) {
	go func() {
		if e := srv.Serve(ln); e != nil && e != http.ErrServerClosed {
			log.Println(e)
		}
	}()
	if e := hostEmit(hostOut, hostMessage{Op: "ready", URL: address}); e != nil {
		log.Println("host channel:", e)
	}
	sailLogC("APP", "macOS host: engine ready, waiting for the host to end it")
	how := hostReadLoop(in, appHostInput{a})
	sailLogC("APP", "macOS host: stopping (%s)", how)
	a.prepareDesktopClose()
	srv.Close()
}
