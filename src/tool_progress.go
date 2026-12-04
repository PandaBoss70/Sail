package main

import (
	"io"
	"sync"
)

// Live progress of a managed-tool install, read by the banner and the External tools page.
// Only byte counts and states are kept here. Nothing about the files themselves.
type toolProgressRow struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"` // waiting, downloading, checking, done, failed
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
}
type toolProgressView struct {
	Active bool              `json:"active"`
	Tools  []toolProgressRow `json:"tools"`
	Done   int64             `json:"done"`
	Total  int64             `json:"total"`
	Error  string            `json:"error,omitempty"`
}

var toolProgress struct {
	mu     sync.Mutex
	active bool
	rows   []toolProgressRow
	err    string
}

// toolProgressAppend adds one more row to the list that is already showing.
func toolProgressAppend(group, name string, total int64) {
	toolProgress.mu.Lock()
	defer toolProgress.mu.Unlock()
	toolProgress.active, toolProgress.err = true, ""
	for i := range toolProgress.rows {
		if toolProgress.rows[i].ID == group {
			toolProgress.rows[i] = toolProgressRow{ID: group, Name: name, State: "waiting", Total: total}
			return
		}
	}
	toolProgress.rows = append(toolProgress.rows, toolProgressRow{ID: group, Name: name, State: "waiting", Total: total})
}

var toolProgressNames = map[string]string{"yt-dlp": "yt-dlp", "deno": "Deno", "ffmpeg": "FFmpeg"}

// toolProgressBegin lists the groups that will be downloaded, with their known sizes, all waiting.
func toolProgressBegin(groups []string, sizes map[string]int64) {
	toolProgress.mu.Lock()
	defer toolProgress.mu.Unlock()
	toolProgress.active, toolProgress.err = true, ""
	toolProgress.rows = nil
	for _, g := range groups {
		n := toolProgressNames[g]
		if n == "" {
			n = g
		}
		toolProgress.rows = append(toolProgress.rows, toolProgressRow{ID: g, Name: n, State: "waiting", Total: sizes[g]})
	}
}
func toolProgressSet(group, state string) {
	toolProgress.mu.Lock()
	defer toolProgress.mu.Unlock()
	for i := range toolProgress.rows {
		if toolProgress.rows[i].ID == group {
			toolProgress.rows[i].State = state
			if state == "done" {
				toolProgress.rows[i].Done = toolProgress.rows[i].Total
			}
		}
	}
}
func toolProgressAdd(group string, n int64) {
	toolProgress.mu.Lock()
	defer toolProgress.mu.Unlock()
	for i := range toolProgress.rows {
		r := &toolProgress.rows[i]
		if r.ID == group {
			if r.State == "waiting" {
				r.State = "downloading"
			}
			r.Done += n
			if r.Total > 0 && r.Done >= r.Total {
				r.Done = r.Total
				r.State = "checking"
			}
		}
	}
}
func toolProgressEnd(errText string) {
	toolProgress.mu.Lock()
	defer toolProgress.mu.Unlock()
	toolProgress.active, toolProgress.err = false, errText
	if errText != "" {
		for i := range toolProgress.rows {
			if s := toolProgress.rows[i].State; s != "done" {
				toolProgress.rows[i].State = "failed"
			}
		}
	}
}

// toolProgressSnapshot adds ffprobe next to FFmpeg: it comes in the same package, so it shares that state.
func toolProgressSnapshot() toolProgressView {
	toolProgress.mu.Lock()
	defer toolProgress.mu.Unlock()
	v := toolProgressView{Active: toolProgress.active, Error: toolProgress.err, Tools: []toolProgressRow{}}
	for _, r := range toolProgress.rows {
		v.Done += r.Done
		v.Total += r.Total
		v.Tools = append(v.Tools, r)
		if r.ID == "ffmpeg" {
			p := r
			p.ID, p.Name, p.Done, p.Total = "ffprobe", "ffprobe", 0, 0
			v.Tools = append(v.Tools, p)
		}
	}
	return v
}

type toolProgressReader struct {
	r     io.Reader
	group string
}

func (p toolProgressReader) Read(b []byte) (int, error) {
	n, e := p.r.Read(b)
	if n > 0 {
		toolProgressAdd(p.group, int64(n))
	}
	return n, e
}
