package main

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// fakePE builds a minimal well-formed PE (one section, 512 bytes of raw data inside the file).
func fakePE(arch string) []byte {
	b := make([]byte, 1024)
	b[0], b[1], b[0x3c] = 'M', 'Z', 0x80
	copy(b[0x80:], "PE\x00\x00")
	machine, magic := 0x8664, 0x20b
	if arch != "x64" {
		machine, magic = 0x14c, 0x10b
	}
	b[0x84], b[0x85] = byte(machine), byte(machine>>8)
	b[0x86] = 1                   // one section
	b[0x94], b[0x95] = 0xf0, 0x00 // optional header size
	b[0x98], b[0x99] = byte(magic), byte(magic>>8)
	s := 0x98 + 0xf0              // section table
	b[s+16], b[s+17] = 0x00, 0x02 // SizeOfRawData 512
	b[s+20], b[s+21] = 0x00, 0x02 // PointerToRawData 512
	copy(b[0x300:], "fake program body")
	return b
}

func mkUpdate(t *testing.T, mod func(m map[string]interface{}, files map[string][]byte)) string {
	prog := fakePE("x64")
	sum := sha256.Sum256(prog)
	m := map[string]interface{}{"name": "sail-update", "version": "0.7.2", "edition": "guest", "arch": "x64",
		"files": []map[string]interface{}{{"path": "Sail.exe", "size": len(prog), "sha256": hex.EncodeToString(sum[:])}}}
	files := map[string][]byte{"Sail.exe": prog}
	if mod != nil {
		mod(m, files)
	}
	mb, _ := json.Marshal(m)
	files["update-manifest.json"] = mb
	p := filepath.Join(t.TempDir(), "u.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	for n, b := range files {
		w, _ := zw.Create(n)
		w.Write(b)
	}
	zw.Close()
	f.Close()
	return p
}

func TestVerifyUpdateZip(t *testing.T) {
	if _, e := verifyUpdateZip(mkUpdate(t, nil), "0.7.1", "guest", "x64"); e != nil {
		t.Fatal(e)
	}
	bad := map[string]func(map[string]interface{}, map[string][]byte){
		"tampered program": func(m map[string]interface{}, f map[string][]byte) { f["Sail.exe"] = append(fakePE("x64"), 1) },
		"extra file":       func(m map[string]interface{}, f map[string][]byte) { f["../evil.dll"] = []byte("x") },
		"traversal name":   func(m map[string]interface{}, f map[string][]byte) { f["sub/Sail.exe"] = []byte("x") },
		"wrong edition":    func(m map[string]interface{}, f map[string][]byte) { m["edition"] = "owner" },
		"wrong arch":       func(m map[string]interface{}, f map[string][]byte) { m["arch"] = "x86" },
		"downgrade":        func(m map[string]interface{}, f map[string][]byte) { m["version"] = "0.7.1" },
		"not a version":    func(m map[string]interface{}, f map[string][]byte) { m["version"] = "latest" },
		"wrong name":       func(m map[string]interface{}, f map[string][]byte) { m["name"] = "other" },
		"unknown field":    func(m map[string]interface{}, f map[string][]byte) { m["run"] = "calc.exe" },
		"manifest path": func(m map[string]interface{}, f map[string][]byte) {
			m["files"].([]map[string]interface{})[0]["path"] = "evil.exe"
		},
		"size mismatch": func(m map[string]interface{}, f map[string][]byte) {
			m["files"].([]map[string]interface{})[0]["size"] = 3
		},
		"not a PE": func(m map[string]interface{}, f map[string][]byte) {
			f["Sail.exe"] = []byte("plain text")
			sum := sha256.Sum256(f["Sail.exe"])
			fl := m["files"].([]map[string]interface{})[0]
			fl["size"], fl["sha256"] = 10, hex.EncodeToString(sum[:])
		},
		"x86 program in x64 update": func(m map[string]interface{}, f map[string][]byte) {
			f["Sail.exe"] = fakePE("x86")
			sum := sha256.Sum256(f["Sail.exe"])
			fl := m["files"].([]map[string]interface{})[0]
			fl["size"], fl["sha256"] = len(f["Sail.exe"]), hex.EncodeToString(sum[:])
		},
		"no program": func(m map[string]interface{}, f map[string][]byte) { delete(f, "Sail.exe") },
	}
	for name, mod := range bad {
		if _, e := verifyUpdateZip(mkUpdate(t, mod), "0.7.1", "guest", "x64"); e == nil {
			t.Errorf("accepted: %s", name)
		}
	}
	if _, e := verifyUpdateZip(filepath.Join(t.TempDir(), "missing.zip"), "0.7.1", "guest", "x64"); e == nil {
		t.Error("missing file")
	}
}

func TestVersionNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.7.1", "0.7.2", true}, {"0.7.9", "0.7.10", true}, {"0.7.1", "0.7.1", false}, {"0.8", "0.7.9", false}, {"0.7.1", "0.7.1.1", true}} {
		if g, e := versionNewer(c.a, c.b); e != nil || g != c.want {
			t.Errorf("%v %v", c, g)
		}
	}
	if _, e := versionNewer("0.7.1", "1.-2"); e == nil {
		t.Error("negative")
	}
}

// Script-output check: runs only when SAIL_UPDATE_ZIP names a ZIP made by packaging/make-update.sh.
func TestVerifyScriptMadeUpdate(t *testing.T) {
	p := os.Getenv("SAIL_UPDATE_ZIP")
	if p == "" {
		t.Skip("set SAIL_UPDATE_ZIP")
	}
	if _, e := verifyUpdateZip(p, "0.7.1", "guest", "x64"); e != nil {
		t.Fatal(e)
	}
}

func signedUpdate(t *testing.T, priv ed25519.PrivateKey, mod func(m map[string]interface{}, files map[string][]byte)) string {
	prog := fakePE("x64")
	sum := sha256.Sum256(prog)
	m := map[string]interface{}{"name": "sail-update", "version": "0.7.2", "edition": "guest", "arch": "x64",
		"files": []map[string]interface{}{{"path": "Sail.exe", "size": len(prog), "sha256": hex.EncodeToString(sum[:])}}}
	files := map[string][]byte{"Sail.exe": prog}
	if mod != nil {
		mod(m, files)
	}
	mb, _ := json.Marshal(m)
	files["update-manifest.json"] = mb
	if priv != nil {
		files["update-manifest.sig"] = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, updateSignedMessage(mb))))
	}
	p := filepath.Join(t.TempDir(), "s.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	for n, b := range files {
		w, _ := zw.Create(n)
		w.Write(b)
	}
	zw.Close()
	f.Close()
	return p
}

// Keys here are generated inside the test; no real signing key exists.
func TestUpdateSignatureTrustRoot(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	pub2, priv2, _ := ed25519.GenerateKey(nil)
	keys := []ed25519.PublicKey{pub}
	if _, e := verifyUpdateCore(signedUpdate(t, priv, nil), "0.7.1", "guest", "x64", keys); e != nil {
		t.Fatal(e)
	}
	// rotation: either of two trusted keys works
	if _, e := verifyUpdateCore(signedUpdate(t, priv2, nil), "0.7.1", "guest", "x64", []ed25519.PublicKey{pub, pub2}); e != nil {
		t.Fatal(e)
	}
	bad := map[string]string{
		"unsigned":          signedUpdate(t, nil, nil),
		"untrusted signer":  signedUpdate(t, priv2, nil),
		"program swapped":   signedUpdate(t, priv, func(m map[string]interface{}, f map[string][]byte) { f["Sail.exe"] = append(fakePE("x64"), 9) }),
		"signed downgrade":  signedUpdate(t, priv, func(m map[string]interface{}, f map[string][]byte) { m["version"] = "0.7.0" }),
		"signed other edit": signedUpdate(t, priv, func(m map[string]interface{}, f map[string][]byte) { m["edition"] = "owner" }),
	}
	for n, p := range bad {
		if _, e := verifyUpdateCore(p, "0.7.1", "guest", "x64", keys); e == nil {
			t.Errorf("accepted: %s", n)
		}
	}
	// signature over a different manifest than the one shipped
	if _, e := verifyUpdateCore(signedUpdate(t, priv, nil), "0.7.1", "guest", "x64", nil); e == nil {
		t.Error("no keys configured must refuse")
	}
}

func TestUpdateProductionTrustRootIsEmptyAndRefuses(t *testing.T) {
	if len(updatePublisherKeys) != 0 {
		t.Fatal("production trust root must stay empty until a key decision is made")
	}
	_, priv, _ := ed25519.GenerateKey(nil)
	if _, e := verifyUpdateTrusted(signedUpdate(t, priv, nil), "0.7.1", "guest", "x64"); e == nil {
		t.Fatal("a build with no publisher key accepted an update")
	}
}

// Unsigned structural check, available to tests ONLY (this file is not part of the program).
func verifyUpdateZip(path, haveVersion, edition, arch string) (*updateManifest, error) {
	return verifyUpdateWith(path, haveVersion, edition, arch, func([]byte, *zip.File) error { return nil })
}
