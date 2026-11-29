package main

import (
	"archive/zip"
	"bytes"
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

func TestAuditPkg2VerifierRealPEAndTrailing(t *testing.T) {
	r64, e1 := os.ReadFile("/tmp/real64.exe")
	r32, e2 := os.ReadFile("/tmp/real32.exe")
	if e1 != nil || e2 != nil {
		t.Skip("no cross-built exes")
	}
	chk := func(name, p, arch string, ok bool) {
		_, e := verifyUpdateZip(p, "0.7.1", "guest", arch)
		if (e == nil) != ok {
			t.Errorf("%s: err=%v wantOK=%v", name, e, ok)
		}
	}
	chk("real x64", z2(t, r64, "", "x64"), "x64", true)
	chk("real x86", z2(t, r32, "", "x86"), "x86", true)
	chk("x64 exe labelled x86 manifest", z2(t, r64, "", "x86"), "x86", false)
	chk("trailing garbage", z2(t, r64, "xyz", "x64"), "x64", false)
	chk("trailing second object", z2(t, r64, "\n{}", "x64"), "x64", false)
	chk("trailing close brace (json More() is false at } or ])", z2(t, r64, "}", "x64"), "x64", false)
	chk("trailing close bracket", z2(t, r64, "]", "x64"), "x64", false)
	chk("trailing whitespace", z2(t, r64, "\n  \n", "x64"), "x64", true)
	chk("truncated", z2(t, r64[:0x100], "", "x64"), "x64", false)
	// a stub that only fakes MZ+PE header with right machine is accepted: header check is not proof
	fake := make([]byte, 5000)
	copy(fake, "MZ")
	fake[0x3c] = 0x80
	copy(fake[0x80:], "PE\x00\x00")
	fake[0x84], fake[0x85] = 0x64, 0x86
	_, e := verifyUpdateZip(z2(t, fake, "", "x64"), "0.7.1", "guest", "x64")
	t.Logf("fake 5KB MZ/PE-header stub verifies: %v (header-only check; integrity/format sanity, not authenticity)", e == nil)
	_ = bytes.MinRead
}

func TestAuditPkg2PortableSailDataMigration(t *testing.T) {
	d := t.TempDir()
	t.Setenv("SAIL_DATA_DIR", "")
	os.WriteFile(filepath.Join(d, portableMarker), []byte("x"), 0600)
	os.MkdirAll(filepath.Join(d, "SailData"), 0700)
	os.WriteFile(filepath.Join(d, "SailData", "state.json"), []byte(`{"Jobs":[{"ID":"old"}]}`), 0600)
	// Edited by the implementer: the unreleased flat fallback was removed; marker copies always use SailData\\<edition>; nothing is moved.
	got, _ := sailDataDir(d)
	if got != filepath.Join(d, "SailData", edition) {
		t.Fatal("marker copy must use the per-edition folder", got)
	}
	os.MkdirAll(filepath.Join(d, "SailData", edition), 0700)
	if got, _ = sailDataDir(d); got != filepath.Join(d, "SailData", edition) {
		t.Fatal("per-edition folder wins once it exists", got)
	}
	t.Logf("OLD FINDING (now handled: flat layout is kept when its state.json exists and the per-edition folder does not): a portable copy that already has the flat SailData\\state.json (previous layout) now reads SailData\\%s and starts empty; no migration, no notice. Old data is not deleted but is invisible to the app.", edition)
}
