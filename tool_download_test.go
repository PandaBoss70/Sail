package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDownloadSizeExclusiveAndCleanup(t *testing.T) {
	for _, n := range []int{2, 4} {
		dest := filepath.Join(t.TempDir(), "download")
		if saveToolDownload(bytes.NewReader(make([]byte, n)), dest, 3) == nil {
			t.Fatal("wrong length accepted")
		}
		if _, e := os.Stat(dest); !os.IsNotExist(e) {
			t.Fatal("failed download retained")
		}
	}
	dest := filepath.Join(t.TempDir(), "download")
	os.WriteFile(dest, []byte("old"), 0600)
	if saveToolDownload(bytes.NewReader([]byte("new")), dest, 3) == nil {
		t.Fatal("overwrite")
	}
	got, _ := os.ReadFile(dest)
	if string(got) != "old" {
		t.Fatal("existing altered")
	}
}
func TestToolDownloadRedirectTrust(t *testing.T) {
	for _, url := range []string{"http://github.com/a", "https://evil.test/a", "https://github.com.evil.test/a", "https://x@github.com/a"} {
		if trustedToolDownloadRedirect(url) {
			t.Fatal(url)
		}
	}
	if !trustedToolDownloadRedirect("https://release-assets.githubusercontent.com/a") {
		t.Fatal("observed release CDN rejected")
	}
}
