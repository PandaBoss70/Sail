package main

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxFile  = 300 << 20
	maxTotal = 600 << 20
)

// safeRelative turns a path inside the package ZIP into a path under the install folder: the one top-level folder of the
// package is removed, and anything that could leave the folder (absolute paths, drive letters, "..", SailData) is refused.
func safeRelative(name string) (string, bool, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	parts := strings.Split(strings.Trim(name, "/"), "/")
	if len(parts) < 2 {
		return "", true, nil // the top-level folder itself, or a stray entry
	}
	rest := parts[1:]
	for _, p := range rest {
		if p == "" || p == "." || p == ".." || strings.ContainsAny(p, ":*?\"<>|") || strings.HasSuffix(p, ".") || strings.HasSuffix(p, " ") {
			return "", false, errors.New("unsafe path in the package: " + name)
		}
	}
	if strings.EqualFold(rest[0], "SailData") {
		return "", true, nil
	}
	return filepath.Join(rest...), false, nil
}

// extractPackage writes the files of the portable package ZIP into dir. Existing files are replaced through a temporary
// name, so a failure never leaves a half-written Sail.exe. The folder SailData is never written.
func extractPackage(zr *zip.Reader, dir string) (int, error) {
	if len(zr.File) == 0 {
		return 0, errors.New("the package is empty")
	}
	var total int64
	sawExe := false
	for _, f := range zr.File {
		_, skip, err := safeRelative(f.Name)
		if err != nil {
			return 0, err
		}
		if skip {
			continue
		}
		if f.FileInfo().Mode()&os.ModeSymlink != 0 {
			return 0, errors.New("the package holds a link: " + f.Name)
		}
		total += int64(f.UncompressedSize64)
		if f.UncompressedSize64 > maxFile || total > maxTotal {
			return 0, errors.New("the package is larger than expected")
		}
	}
	n := 0
	for _, f := range zr.File {
		rel, skip, _ := safeRelative(f.Name)
		if skip {
			continue
		}
		target := filepath.Join(dir, rel)
		if f.FileInfo().IsDir() {
			if e := os.MkdirAll(target, 0755); e != nil {
				return n, e
			}
			continue
		}
		if e := os.MkdirAll(filepath.Dir(target), 0755); e != nil {
			return n, e
		}
		src, e := f.Open()
		if e != nil {
			return n, e
		}
		tmp := target + ".setup-new"
		out, e := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
		if e != nil {
			src.Close()
			return n, e
		}
		_, e = io.Copy(out, io.LimitReader(src, maxFile+1))
		src.Close()
		if ce := out.Close(); e == nil {
			e = ce
		}
		if e != nil {
			os.Remove(tmp)
			return n, e
		}
		os.Remove(target)
		if e := os.Rename(tmp, target); e != nil {
			os.Remove(tmp)
			return n, e
		}
		if strings.EqualFold(rel, "Sail.exe") {
			sawExe = true
		}
		n++
	}
	if !sawExe {
		return n, errors.New("the package does not contain Sail.exe")
	}
	return n, nil
}
