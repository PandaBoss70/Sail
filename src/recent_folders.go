package main

import (
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
)

const maxRecentFolders = 10

// recentFoldersWith returns the list with folder moved to the front. Only absolute folders are kept; on Windows two
// spellings that differ only by letter case are the same folder. The list never holds more than maxRecentFolders.
func recentFoldersWith(list []string, folder string) []string {
	folder = filepath.Clean(strings.TrimSpace(folder))
	if !filepath.IsAbs(folder) {
		return list
	}
	same := func(a, b string) bool {
		if runtime.GOOS == "windows" {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	out := []string{folder}
	for _, v := range list {
		if len(out) >= maxRecentFolders {
			break
		}
		if filepath.IsAbs(v) && !same(v, folder) {
			dup := false
			for _, o := range out {
				dup = dup || same(o, v)
			}
			if !dup {
				out = append(out, v)
			}
		}
	}
	return out
}

func (a *App) clearRecentFolders(w http.ResponseWriter) {
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.state.RecentFolders
	a.state.RecentFolders = nil
	if e := a.save(); e != nil {
		a.state.RecentFolders = old
		http.Error(w, e.Error(), 400)
		return
	}
	jsonOut(w, map[string]bool{"ok": true})
}
