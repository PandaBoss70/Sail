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

// hostWaitQuit blocks until a line "quit" arrives ("quit") or the input ends or fails ("eof").
func hostWaitQuit(r io.Reader) string {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "quit" {
			return "quit"
		}
	}
	return "eof"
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
	how := hostWaitQuit(in)
	sailLogC("APP", "macOS host: stopping (%s)", how)
	a.prepareDesktopClose()
	srv.Close()
}
