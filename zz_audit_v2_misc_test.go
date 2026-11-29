package main

// Retained auditor regressions moved out of the parked apply file so they run normally.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// D: duplicate keys differing only in case are not duplicates for strictJSONOnce, but Go's decoder
// matches struct fields case-insensitively and keeps the last one.
func TestAuditStrictJSONCaseDuplicate(t *testing.T) {
	raw := []byte(`{"name":"sail-update","Name":"other","version":"1"}`)
	if strictJSONOnce(raw) == nil {
		var m updateManifest
		json.Unmarshal(raw, &m)
		t.Errorf("DEFECT: case-variant duplicate key accepted; decoder keeps %q", m.Name)
	}
	// Edited by the implementer: generic keys replaced with allowlisted manifest keys.
	for _, s := range []string{`{"name":1}{"files":2}`, `{"name":1} x`, `{"name":1}}`, `{"name":{"files":1,"files":2}}`, `{"name":[{"path":1,"path":2}]}`, `{"n\u0061me":1,"name":2}`} {
		if strictJSONOnce([]byte(s)) == nil {
			t.Errorf("accepted %s", s)
		}
	}
	if strictJSONOnce([]byte("  {\"name\":1}\n\t ")) != nil {
		t.Error("whitespace-only tail rejected")
	}
}

// I: portable legacy fallback flips to an empty per-edition folder once that folder exists.
func TestAuditPortableFallbackFlip(t *testing.T) {
	exe := t.TempDir()
	t.Setenv("SAIL_DATA_DIR", "")
	os.WriteFile(filepath.Join(exe, portableMarker), []byte("x"), 0o600)
	flat := filepath.Join(exe, "SailData")
	os.MkdirAll(flat, 0o700)
	os.WriteFile(filepath.Join(flat, "state.json"), []byte("{}"), 0o600)
	d1, _ := sailDataDir(exe)
	os.MkdirAll(filepath.Join(flat, edition), 0o700)
	d2, _ := sailDataDir(exe)
	if d1 != d2 {
		t.Errorf("DEFECT: data dir flips %s -> %s when an empty edition folder appears; old state.json is silently left behind", d1, d2)
	}
}

// E: PE check on real cross-built executables, truncation and tampering.
func TestAuditPEReal(t *testing.T) {
	for arch, p := range map[string]string{"x64": "/tmp/real64.exe", "x86": "/tmp/real32.exe"} {
		b, e := os.ReadFile(p)
		if e != nil {
			t.Skip()
		}
		if !looksLikeWindowsProgram(b[:4096], arch, int64(len(b))) {
			t.Errorf("%s real exe rejected", arch)
		}
		other := map[string]string{"x64": "x86", "x86": "x64"}[arch]
		if looksLikeWindowsProgram(b[:4096], other, int64(len(b))) {
			t.Errorf("%s accepted as %s", arch, other)
		}
		if looksLikeWindowsProgram(b[:4096], arch, int64(len(b))-1000000) {
			t.Errorf("%s truncated size accepted", arch)
		}
	}
	// header-only fakes: zero-size section is enough
	b := fakePE("x64")
	s := 0x98 + 0xf0
	b[s+16], b[s+17], b[s+20], b[s+21] = 0, 0, 0, 0
	if looksLikeWindowsProgram(b, "x64", int64(len(b))) {
		t.Log("NOTE: header-only PE with an empty section still passes (structural check only)")
	}
}
