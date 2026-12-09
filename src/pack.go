package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Pack into ZIP: a finished download is written into a new ZIP beside it. The original is never changed.
// Files that are compressed already are stored as they are, which is as small and much faster.

var storedExts = map[string]bool{".zip": true, ".7z": true, ".rar": true, ".gz": true, ".xz": true, ".bz2": true, ".zst": true,
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true, ".mp3": true, ".m4a": true, ".aac": true, ".ogg": true, ".opus": true, ".flac": true,
	".mp4": true, ".mkv": true, ".webm": true, ".mov": true, ".avi": true, ".pdf": true, ".docx": true, ".xlsx": true, ".pptx": true, ".apk": true, ".jar": true}

func (a *App) startPack(id string) error {
	for _, j := range a.state.Jobs {
		if j.ID != id {
			continue
		}
		if j.PackResult == "running" {
			return errors.New("This file is already being packed")
		}
		p, e := a.completedPath(j)
		if e != nil {
			return e
		}
		if st, e := os.Stat(p); e != nil || !st.Mode().IsRegular() {
			return errors.New("The finished file was not found")
		}
		j.PackResult = "running"
		safeGo("packing a download", func() { a.runPack(id, p) })
		return nil
	}
	return errors.New("download not found")
}

func (a *App) runPack(id, src string) {
	result, name := "failed", ""
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, j := range a.state.Jobs {
			if j.ID == id {
				j.PackResult, j.PackName = result, name
			}
		}
		a.save()
	}()
	out, e := packFile(src)
	if e != nil {
		sailLogC("PACK", "pack: could not pack the file: %v", e)
		return
	}
	result, name = "done", filepath.Base(out)
}

// packFile writes src into "<name>.zip" beside it (or "<name> (2).zip" and so on) and returns the ZIP's path.
func packFile(src string) (string, error) {
	dir, base := filepath.Split(src)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	if stem == "" {
		stem = base
	}
	dest := filepath.Join(dir, stem+".zip")
	for n := 2; ; n++ {
		if _, e := os.Lstat(dest); os.IsNotExist(e) {
			break
		}
		if n > 999 {
			return "", errors.New("no free name for the ZIP")
		}
		dest = filepath.Join(dir, fmt.Sprintf("%s (%d).zip", stem, n))
	}
	in, e := os.Open(src)
	if e != nil {
		return "", e
	}
	defer in.Close()
	st, e := in.Stat()
	if e != nil {
		return "", e
	}
	tmp := dest + ".sail-tmp"
	f, e := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return "", e
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(tmp)
		}
	}()
	zw := zip.NewWriter(f)
	hdr, e := zip.FileInfoHeader(st)
	if e != nil {
		return "", e
	}
	hdr.Name = base
	hdr.Method = zip.Deflate
	if storedExts[strings.ToLower(filepath.Ext(base))] {
		hdr.Method = zip.Store
	}
	w, e := zw.CreateHeader(hdr)
	if e != nil {
		return "", e
	}
	if _, e = io.Copy(w, in); e != nil {
		return "", e
	}
	if e = zw.Close(); e != nil {
		return "", e
	}
	if e = f.Close(); e != nil {
		return "", e
	}
	if e = os.Rename(tmp, dest); e != nil {
		return "", e
	}
	ok = true
	return dest, nil
}
