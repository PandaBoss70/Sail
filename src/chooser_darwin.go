//go:build darwin

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// runOsascript runs /usr/bin/osascript with the given arguments and returns its combined output. Tests replace it.
var runOsascript = func(args ...string) ([]byte, error) {
	return exec.Command("/usr/bin/osascript", args...).CombinedOutput()
}

// chooseFolderScript is fixed text. The start folder is passed as a trailing argument and read with "on run argv",
// so a folder name can never become part of the script. "activate" with no target brings osascript itself to the front
// so the dialog opens above other windows; it sends no Apple Event to another app, so macOS never asks for Automation
// permission (telling System Events to activate did, and once that was denied the picker could not open at all).
func chooseFolderScript() string {
	return `on run argv
	set startPath to ""
	if (count of argv) > 0 then set startPath to item 1 of argv
	activate
	if startPath is not "" then
		try
			return POSIX path of (choose folder with prompt "Choose a folder" default location (POSIX file startPath))
		on error number n
			if n is -128 then error number -128
		end try
	end if
	return POSIX path of (choose folder with prompt "Choose a folder")
end run`
}

func chooseFolder(initial string) (string, error) {
	// A start folder that does not exist makes the script fall back to the default location.
	out, e := runOsascript("-e", chooseFolderScript(), initial)
	if e != nil {
		if bytes.Contains(out, []byte("(-128)")) { // "User canceled. (-128)"
			return "", nil
		}
		return "", fmt.Errorf("The folder browser could not open: %v", e)
	}
	p := strings.TrimSpace(string(out))
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	return p, nil
}

// extensionFolderForUser copies the browser extension that ships inside the app to a folder the user can pick from the
// browser's extension page. The copy is replaced each time so it follows app updates.
func extensionFolderForUser(dataDir string) (string, error) {
	return extensionFolderFromBundle(executableDir(), dataDir)
}

func extensionFolderFromBundle(exeDir, dataDir string) (string, error) {
	src := filepath.Join(exeDir, "..", "Resources", "Browser-Extension")
	if st, e := os.Stat(src); e != nil || !st.IsDir() {
		return "", errors.New("The browser extension was not found in the app.")
	}
	dst := filepath.Join(dataDir, "Browser-Extension")
	if e := os.RemoveAll(dst); e != nil {
		return "", e
	}
	if e := copyRegularTree(src, dst); e != nil {
		return "", e
	}
	return dst, nil
}

// copyRegularTree copies directories and regular files only. Symbolic links and anything else are skipped, never followed.
func copyRegularTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(src, p)
		if e != nil {
			return e
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case d.Type().IsRegular():
			in, e := os.Open(p)
			if e != nil {
				return e
			}
			defer in.Close()
			out, e := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if e != nil {
				return e
			}
			if _, e = io.Copy(out, in); e != nil {
				out.Close()
				return e
			}
			return out.Close()
		}
		return nil
	})
}
