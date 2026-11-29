package main

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (a *App) completedPath(j *Job) (string, error) {
	if j.Status != "complete" || j.Running {
		return "", errors.New("File is not complete")
	}
	root, e := filepath.Abs(a.jobFolder(j))
	if e != nil {
		return "", e
	}
	target, e := filepath.Abs(filepath.Join(root, j.Name))
	if e != nil {
		return "", e
	}
	relative, e := filepath.Rel(root, target)
	if e != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return "", errors.New("Completed file is unavailable")
	}
	st, e := os.Stat(target)
	if e != nil || !st.Mode().IsRegular() {
		return "", errors.New("Completed file is unavailable")
	}
	return target, nil
}
func (a *App) completedAction(w http.ResponseWriter, id, action string, expected ...string) {
	for _, j := range a.state.Jobs {
		if j.ID != id {
			continue
		}
		path, e := a.completedPath(j)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		if action == "hash" {
			want := ""
			if len(expected) > 0 {
				want = expected[0]
			}
			res, e := checkFileHash(path, want)
			if e != nil {
				http.Error(w, e.Error(), 400)
				return
			}
			jsonOut(w, res)
			return
		}
		if action == "folder" {
			e = openFolder(filepath.Dir(path))
		} else if action == "file" {
			e = openBrowser(path)
		} else {
			http.Error(w, "Invalid request", 400)
			return
		}
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}
	http.Error(w, "Download not found", 400)
}
