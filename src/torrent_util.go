package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// safeFolderName turns a torrent name into one plain folder name: no path parts, no characters Windows refuses.
func safeFolderName(name string) string {
	if i := strings.LastIndex(name, "."); i > 0 && len(name)-i <= 6 {
		name = name[:i]
	}
	var b strings.Builder
	for _, r := range name {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			r = '_'
		}
		b.WriteRune(r)
	}
	n := strings.Trim(strings.TrimSpace(b.String()), ". ")
	if len(n) > 120 {
		n = n[:120]
	}
	return n
}

// uniquePath returns p, or p with " (2)", " (3)" ... before the extension when p exists.
func uniquePath(p string) string {
	if _, err := os.Stat(p); err != nil {
		return p
	}
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 2; i < 1000; i++ {
		c := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(c); err != nil {
			return c
		}
	}
	return p
}
