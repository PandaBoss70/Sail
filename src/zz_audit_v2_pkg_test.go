package main

import (
	"archive/zip"
	"bytes"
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

// Data directory precedence.
func TestAuditPkgDataDirPrecedence(t *testing.T) {
	d := t.TempDir()
	t.Setenv("SAIL_DATA_DIR", "")
	got, _ := sailDataDir(d)
	if strings.HasPrefix(got, d) {
		t.Fatal("no marker must not be portable", got)
	}
	os.WriteFile(filepath.Join(d, portableMarker), []byte("x"), 0600)
	if got, _ = sailDataDir(d); got != filepath.Join(d, "SailData", edition) {
		t.Fatal(got)
	}
	// directory / symlink named like the marker is not a marker
	d2 := t.TempDir()
	os.Mkdir(filepath.Join(d2, portableMarker), 0700)
	if portableCopy(d2) {
		t.Fatal("dir marker")
	}
	d3 := t.TempDir()
	os.WriteFile(filepath.Join(d3, "real"), []byte("x"), 0600)
	os.Symlink(filepath.Join(d3, "real"), filepath.Join(d3, portableMarker))
	if portableCopy(d3) {
		t.Fatal("symlink marker")
	}
	// env override beats marker
	t.Setenv("SAIL_DATA_DIR", t.TempDir())
	got, _ = sailDataDir(d)
	if strings.HasPrefix(got, d) {
		t.Fatal("env must win")
	}
	t.Logf("note: with SAIL_DATA_DIR set a portable copy writes data outside its folder (README says nothing is written to the profile); startupPortable() still blocks startup changes")
	// edition not part of portable path
	t.Setenv("SAIL_DATA_DIR", "")
	os.WriteFile(filepath.Join(d, portableMarker), []byte("x"), 0600)
	if got, _ = sailDataDir(d); !strings.HasSuffix(got, filepath.Join("SailData", edition)) {
		t.Fatal("edition must separate portable data", got)
	}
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

func TestAuditPkgUpdateVerifier(t *testing.T) {
	exe := fakePE("x64")
	ok := func(name, p string, wantOK bool) {
		_, e := verifyUpdateZip(p, "0.7.1", "guest", "x64")
		if (e == nil) != wantOK {
			t.Errorf("%s: err=%v wantOK=%v", name, e, wantOK)
		}
	}
	z := func(mf []byte, e []byte) string {
		return mkZip(t, map[string][]byte{"Sail.exe": e, "update-manifest.json": mf}, []string{"Sail.exe", "update-manifest.json"})
	}
	ok("valid", z(manifest("0.7.2", "guest", "x64", exe, ""), exe), true)
	ok("older", z(manifest("0.7.0", "guest", "x64", exe, ""), exe), false)
	ok("same", z(manifest("0.7.1", "guest", "x64", exe, ""), exe), false)
	ok("edition", z(manifest("0.7.2", "owner", "x64", exe, ""), exe), false)
	ok("arch", z(manifest("0.7.2", "guest", "x86", exe, ""), exe), false)
	ok("tampered exe", z(manifest("0.7.2", "guest", "x64", exe, ""), []byte("different bytes!!")), false)
	ok("version junk", z(manifest("0.7.2+1", "guest", "x64", exe, ""), exe), false)
	ok("version 5 parts", z(manifest("0.7.2.1.1", "guest", "x64", exe, ""), exe), false)
	ok("0.7.10 > 0.7.9", z(manifest("0.7.10", "guest", "x64", exe, ""), exe), true)
	ok("subdir name", mkZip(t, map[string][]byte{"sub/Sail.exe": exe, "update-manifest.json": manifest("0.7.2", "guest", "x64", exe, "")}, []string{"sub/Sail.exe", "update-manifest.json"}), false)
	ok("backslash name", mkZip(t, map[string][]byte{"..\\Sail.exe": exe, "update-manifest.json": manifest("0.7.2", "guest", "x64", exe, "")}, []string{"..\\Sail.exe", "update-manifest.json"}), false)
	ok("dup program", func() string {
		p := filepath.Join(t.TempDir(), "d.zip")
		f, _ := os.Create(p)
		zw := zip.NewWriter(f)
		for _, n := range []string{"Sail.exe", "Sail.exe", "update-manifest.json"} {
			w, _ := zw.Create(n)
			if n == "update-manifest.json" {
				w.Write(manifest("0.7.2", "guest", "x64", exe, ""))
			} else {
				w.Write(exe)
			}
		}
		zw.Close()
		f.Close()
		return p
	}(), false)
	// findings, logged and asserted as defects
	_, e := verifyUpdateZip(z(manifest("0.7.2", "guest", "x64", exe, "\n{\"extra\":1}"), exe), "0.7.1", "guest", "x64")
	if e == nil {
		t.Errorf("DEFECT: trailing JSON after the manifest object is accepted")
	}
	if _, e := verifyUpdateZip(z(manifest("0.7.2", "guest", "x64", []byte("not a PE at all"), ""), []byte("not a PE at all")), "0.7.1", "guest", "x64"); e == nil {
		t.Errorf("DEFECT: non-PE payload verifies")
	}
	_, e = verifyUpdateZip(z(manifest("0.7.2", "guest", "x64", exe, ""), exe), "0.7.1", "guest", "x64")
	if e == nil {
		t.Logf("OPEN (not a defect of integrity checking): authenticity is absent. Edition, arch and version are only what the ZIP declares about itself; the hash is inside the same ZIP, so this is corruption detection, not authenticity (no signature), and a downgrade can be labelled newer")
	}
	// empty zip / huge declared sizes
	ok("empty", mkZip(t, nil, nil), false)
	big := manifest("0.7.2", "guest", "x64", exe, "")
	ok("manifest missing hash", z(bytes.Replace(big, []byte(`"sha256":"`), []byte(`"sha256":"00`), 1), exe), false)
}
