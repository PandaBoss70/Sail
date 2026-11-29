package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Suggestion only. Disk reads never hold mu; final acceptance rechecks collisions.
func (a *App) suggestUnusedFilename(id, folder, name string) (string, error) {
	a.mu.Lock()
	var job *Job
	for _, j := range a.state.Jobs {

		if j.ID == id {
			job = j
			break
		}
	}
	if job == nil || job.Status != "pending" || job.IsVideo {
		a.mu.Unlock()
		return "", errors.New("Filename suggestions require a pending direct download")
	}
	a.mu.Unlock()
	folder = strings.TrimSpace(folder)
	if !filepath.IsAbs(folder) {
		return "", errors.New("Choose an absolute destination folder")
	}
	used := map[string]bool{}
	f, e := os.Open(folder)
	if e == nil {
		defer f.Close()
		entries, readError := f.Readdirnames(100001)
		if readError != nil && readError != io.EOF {
			return "", errors.New("Could not read the destination folder. Check the folder and its access permissions")
		}
		if len(entries) > 100000 {
			return "", errors.New("Too many destination entries to suggest a filename")
		}
		for _, entry := range entries {
			used[strings.ToLower(entry)] = true
		}
	} else if !os.IsNotExist(e) {
		return "", errors.New("Could not read the destination folder. Check the folder and its access permissions")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.hasJob(id) || job.Status != "pending" || job.IsVideo {
		return "", errors.New("Filename suggestions require a pending direct download")
	}
	for _, j := range a.state.Jobs {
		if j.ID == id {
			continue
		}
		for _, path := range a.jobReservedDestinations(j) {
			if strings.EqualFold(filepath.Dir(path), filepath.Clean(folder)) {
				used[strings.ToLower(filepath.Base(path))] = true
			}
		}
	}

	name = suggestionSafeName(name)
	if !used[strings.ToLower(name)] {
		return name, nil
	}
	ext := filepath.Ext(name)
	for _, compound := range []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst"} {
		if strings.HasSuffix(strings.ToLower(name), compound) {
			ext = name[len(name)-len(compound):]
			break
		}
	}
	stem := strings.TrimSuffix(name, ext)
	for n := 1; n <= 10000; n++ {
		suffix := fmt.Sprintf(" (%d)", n)
		budget := 120 - len([]rune(ext)) - len([]rune(suffix))
		if budget < 1 {
			ext = ""
			budget = 120 - len([]rune(suffix))
		}
		base := []rune(stem)
		if len(base) > budget {
			base = base[:budget]
		}
		candidate := safeName(string(base) + suffix + ext)
		if !used[strings.ToLower(candidate)] {
			return candidate, nil
		}
	}
	return "", errors.New("No unused filename found. Choose another name or folder")
}

// Only this opt-in suggestion preserves suffixes on overlong input. It does not
// change naming of existing downloads or other admission paths.
func suggestionSafeName(raw string) string {
	name := filepath.Base(strings.ReplaceAll(raw, "\\", "/"))
	ext := filepath.Ext(name)
	for _, compound := range []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst"} {
		if strings.HasSuffix(strings.ToLower(name), compound) {
			ext = name[len(name)-len(compound):]
			break
		}
	}
	if strings.TrimSuffix(name, ext) == "" || len([]rune(ext)) > 32 {
		return safeName(name)
	}
	stem := safeName(strings.TrimSuffix(name, ext))
	ext = strings.TrimSpace(ext)
	if ext != "" && safeName("x"+ext) != "x"+ext {
		return safeName(name)
	}
	budget := 120 - len([]rune(ext))
	base := []rune(stem)
	if len(base) > budget {
		base = base[:budget]
	}
	return safeName(string(base) + ext)
}
