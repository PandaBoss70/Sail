package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Dynamic workspaces reject symlink path components instead of guessing whether
// two lexical folders name the same storage. Missing tails are allowed.
func validateDynamicPlainPath(path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("Dynamic workspace paths must be absolute")
	}
	if runtime.GOOS == "windows" {
		if strings.HasPrefix(path, `\\`) || strings.Contains(strings.TrimPrefix(path, filepath.VolumeName(path)), ":") {
			return errors.New("Dynamic paths require a local drive path without alternate streams")
		}
		tail := strings.TrimPrefix(path, filepath.VolumeName(path))
		for _, part := range strings.FieldsFunc(tail, func(r rune) bool { return r == '/' || r == '\\' }) {
			if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
				return errors.New("Dynamic path components cannot end in a dot or space")
			}
		}
	}
	path = filepath.Clean(path)
	for current := path; ; current = filepath.Dir(current) {
		info, e := os.Lstat(current)
		if e == nil {
			if e = validateDynamicPlatformComponent(current); e != nil {
				return e
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return errors.New("Dynamic workspace paths cannot contain symbolic links")
			}
		} else if !os.IsNotExist(e) {
			return e
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
	}
	return nil
}

func validateDynamicOutputPaths(control, data, final string) error {
	for _, path := range []string{control, data, final} {
		if e := validateDynamicPlainPath(path); e != nil {
			return e
		}
	}
	if dynamicPathsOverlap(control, data) || dynamicPathsOverlap(control, final) || dynamicPathsOverlap(data, final) {
		return errors.New("Keep dynamic output outside control and data folders")
	}
	return nil
}
