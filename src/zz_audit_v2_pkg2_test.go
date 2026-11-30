package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func z2(t *testing.T, exe []byte, tail string, arch string) string {
	h := sha256.Sum256(exe)
	mf := fmt.Sprintf(`{"name":"sail-update","version":"0.7.2","edition":"guest","arch":"%s","files":[{"path":"Sail.exe","size":%d,"sha256":"%s"}]}%s`, arch, len(exe), hex.EncodeToString(h[:]), tail)
	p := filepath.Join(t.TempDir(), "u.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("Sail.exe")
	w.Write(exe)
	w, _ = zw.Create("update-manifest.json")
	w.Write([]byte(mf))
	zw.Close()
	f.Close()
	return p
}

func TestAuditPkg2StartupOffOnlyOwn(t *testing.T) {
	a, f := startupApp(t)
	f.has, f.val = true, `"D:\other\Sail.exe" --sail-startup`
	c := startupCall(a, "http://"+a.host, false, a.settingsTokens()["startup-set"])
	if c == 200 || !f.has || f.sets != 0 {
		t.Fatal("other entry touched", c, f.has, f.sets)
	}
	b, g := startupApp(t) // absent: no-op without writes
	if c := startupCall(b, "http://"+b.host, false, b.settingsTokens()["startup-set"]); c != 200 || g.sets != 0 {
		t.Fatal("absent", c, g.sets)
	}
	d, h := startupApp(t) // own entry removed
	h.has, h.val = true, `"C:\Program Files\Sail\Sail.exe" --sail-startup`
	if c := startupCall(d, "http://"+d.host, false, d.settingsTokens()["startup-set"]); c != 200 || h.has {
		t.Fatal("own not removed", c)
	}
	e, k := startupApp(t) // unreadable
	k.getErr = os.ErrPermission
	if c := startupCall(e, "http://"+e.host, false, e.settingsTokens()["startup-set"]); c == 200 || k.sets != 0 {
		t.Fatal("unreadable", c)
	}
}
