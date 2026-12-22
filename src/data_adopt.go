package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

// adoptInstalledData protects the user's data when a new copy of Sail starts
// with a fresh, empty SailData folder while the installed copy's SailData
// (settings, keys, metadata cache, subtitles, torrent list) exists elsewhere.
// It copies the essential entries over, never overwriting anything already
// present, and does nothing when the current folder already holds real data.
var adoptEntries = []string{
	"state.json", "torrents.json", "meta-keys.dat", "subtitle-keys.dat",
	"adult-lock.dat", "connection.json", "window-state.json",
	"meta-cache", "subtitles",
}

func hasRealData(dir string) bool {
	for _, n := range []string{"state.json", "meta-keys.dat", "subtitle-keys.dat", "torrents.json"} {
		if fi, e := os.Stat(filepath.Join(dir, n)); e == nil && fi.Size() > 2 {
			return true
		}
	}
	return false
}

func adoptInstalledData(dir string, candidates []string) int {
	// A copy that already holds the user's keys is the real one; a fresh
	// copy that ran once has state but no keys, and still needs adoption.
	if _, e := os.Stat(filepath.Join(dir, "meta-keys.dat")); e == nil {
		return 0
	}
	if _, e := os.Stat(filepath.Join(dir, "subtitle-keys.dat")); e == nil {
		return 0
	}
	for _, cand := range candidates {
		if cand == "" || strings.EqualFold(filepath.Clean(cand), filepath.Clean(dir)) || !hasRealData(cand) {
			continue
		}
		copied := 0
		for _, name := range adoptEntries {
			src := filepath.Join(cand, name)
			dst := filepath.Join(dir, name)
			if _, e := os.Lstat(dst); e == nil {
				continue
			}
			if copyTreeAdopt(src, dst) == nil {
				copied++
			}
		}
		if copied > 0 {
			return copied
		}
	}
	return 0
}

func copyTreeAdopt(src, dst string) error {
	fi, e := os.Stat(src)
	if e != nil {
		return e
	}
	if !fi.IsDir() {
		if e := os.MkdirAll(filepath.Dir(dst), 0755); e != nil {
			return e
		}
		in, e := os.Open(src)
		if e != nil {
			return e
		}
		defer in.Close()
		tmp := dst + ".adopt-new"
		out, e := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		if _, e := io.Copy(out, in); e != nil {
			out.Close()
			os.Remove(tmp)
			return e
		}
		if e := out.Close(); e != nil {
			os.Remove(tmp)
			return e
		}
		return os.Rename(tmp, dst)
	}
	if e := os.MkdirAll(dst, 0755); e != nil {
		return e
	}
	entries, e := os.ReadDir(src)
	if e != nil {
		return e
	}
	for _, en := range entries {
		if en.Type()&os.ModeSymlink != 0 {
			continue
		}
		_ = copyTreeAdopt(filepath.Join(src, en.Name()), filepath.Join(dst, en.Name()))
	}
	return nil
}

// installedDataCandidates lists SailData folders of an installed copy: the
// default per-user install location plus, on Windows, the recorded one.
func installedDataCandidates() []string {
	var out []string
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		out = append(out, filepath.Join(la, "Programs", "Sail", "SailData"))
	}
	if d := recordedInstallDataDir(); d != "" {
		out = append(out, d)
	}
	return out
}
