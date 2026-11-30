package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Startup: "off" while the Run value points at ANOTHER copy.
func TestAuditPkgStartupOffDeletesOtherCopyEntry(t *testing.T) {
	a, f := startupApp(t)
	f.has, f.val = true, `"D:\other\Sail.exe" --sail-startup`
	c := startupCall(a, "http://"+a.host, false, a.settingsTokens()["startup-set"])
	t.Logf("off with an other-copy entry -> HTTP %d, entry still present=%v value=%q", c, f.has, f.val)
	if !f.has {
		t.Errorf("DEFECT: switching OFF from a copy that is not the registered one deleted the other copy's startup entry (state was 'other')")
	}
}

func TestAuditPkgStartupStaleTokenAndReadback(t *testing.T) {
	a, f := startupApp(t)
	tok := a.settingsTokens()["startup-set"]
	f.has, f.val = true, `"D:\other\Sail.exe" --sail-startup` // changed after the page loaded
	if c := startupCall(a, "http://"+a.host, true, tok); c != 409 || f.sets != 0 {
		t.Fatal("stale token accepted", c, f.sets)
	}
	// only one Run value written, name fixed
	b, g := startupApp(t)
	if c := startupCall(b, "http://"+b.host, true, b.settingsTokens()["startup-set"]); c != 200 || g.val != `"C:\Program Files\Sail\Sail.exe" --sail-startup` {
		t.Fatal(c, g.val)
	}
}

// The installer script must contain no deletion of data, files or registry values.
func installerScriptCode(t *testing.T) string {
	b, e := os.ReadFile(filepath.Join("packaging", "Sail.iss"))
	if e != nil {
		t.Fatal(e)
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), ";") {
			out = append(out, l)
		}
	}
	return strings.ToLower(strings.Join(out, "\n"))
}

func mkZip(t *testing.T, files map[string][]byte, order []string) string {
	p := filepath.Join(t.TempDir(), "u.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	for _, n := range order {
		w, _ := zw.Create(n)
		w.Write(files[n])
	}
	zw.Close()
	f.Close()
	return p
}

func manifest(ver, ed, arch string, exe []byte, extra string) []byte {
	h := sha256.Sum256(exe)
	return []byte(fmt.Sprintf(`{"name":"sail-update","version":"%s","edition":"%s","arch":"%s","files":[{"path":"Sail.exe","size":%d,"sha256":"%s"}]}%s`, ver, ed, arch, len(exe), hex.EncodeToString(h[:]), extra))
}
