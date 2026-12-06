package main

import (
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
)

// pageServes counts how many times the Sail page was requested. The separate window process reports it when a window stays blank.
var pageServes atomic.Int64

var viewLoaded = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

func viewKey(kind, id string) string { return kind + "=" + id }

// appendWindowLog adds one line to the application log (kept for the window code).
func appendWindowLog(dir, line string) { writeAppLog(dir, "[WINDOW] "+line) }

// viewReport receives the load confirmation and script errors from a separate Sail window.
func (a *App) viewReport(w http.ResponseWriter, r *http.Request, route string) {
	if route == "view-loaded" && r.Method == "GET" {
		viewLoaded.Lock()
		ok := viewLoaded.m[viewKey(r.URL.Query().Get("kind"), r.URL.Query().Get("id"))]
		viewLoaded.Unlock()
		jsonOut(w, map[string]interface{}{"loaded": ok, "served": pageServes.Load()})
		return
	}
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", 405)
		return
	}
	var q struct{ Kind, ID, Message, Details string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&q) != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	switch q.Kind {
	// Every kind that can open as its own window must be listed here, or the page's load confirmation is
	// refused with 400 and the window shows the could-not-load page even though the page itself is fine.
	case "preflight", "progress", "quality", "complete", "playlistdone", "torrentadd", "watch":
	default:
		http.Error(w, "Invalid request", 400)
		return
	}
	if route == "view-loaded" {
		viewLoaded.Lock()
		if len(viewLoaded.m) > 500 {
			viewLoaded.m = map[string]bool{}
		}
		viewLoaded.m[viewKey(q.Kind, q.ID)] = true
		viewLoaded.Unlock()
		sailLogC("WINDOW", "%s window page loaded: %s", q.Kind, q.Details)
	} else {
		m := []rune(q.Message)
		if len(m) > 500 {
			m = m[:500]
		}
		appendWindowLog(a.dir, q.Kind+" window script error: "+string(m))
	}
	jsonOut(w, map[string]bool{"ok": true})
}
