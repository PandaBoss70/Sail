package main

import (
	"errors"
	"os"
	"path/filepath"
)

func existingDynamicAncestor(path string) (string, error) {
	for {
		info, e := os.Stat(path)
		if e == nil {
			if !info.IsDir() {
				return "", errors.New("Dynamic destination ancestor is not a folder")
			}
			return path, nil
		}
		if !os.IsNotExist(e) {
			return "", e
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", e
		}
		path = parent
	}
}

// A planned final path lets preflight account for both remaining parts and the
// assembled file on the same volume, or check each volume independently. It
// does not reserve space and cannot promise later writes will succeed.
func preflightDynamicDownloadSpace(directory, final string, total, confirmed int64) error {
	remaining := uint64(total - confirmed)
	if final == "" {
		return ensureDynamicSpace(directory, remaining)
	}
	if e := validateDynamicPlainPath(final); e != nil {
		return e
	}
	if dynamicPathsOverlap(directory, final) {
		return errors.New("Keep planned dynamic final destination outside parts")
	}
	ancestor, e := existingDynamicAncestor(filepath.Dir(final))
	if e != nil {
		return e
	}
	same, e := sameDynamicVolume(directory, ancestor)
	if e != nil {
		return e
	}
	if same {
		return ensureDynamicSpace(directory, remaining+uint64(total))
	}
	if e = ensureDynamicSpace(directory, remaining); e != nil {
		return e
	}
	return ensureDynamicSpace(ancestor, uint64(total))
}
