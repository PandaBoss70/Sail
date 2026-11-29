package main

import (
	"archive/zip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Edited by the implementer: the old header-only stub is rejected by the stricter PE sanity check.
func peStub(arch string) []byte { return fakePE(arch) }

func sman(ver, ed, arch string, exe []byte) []byte {
	h := sha256.Sum256(exe)
	return []byte(fmt.Sprintf(`{"name":"sail-update","version":"%s","edition":"%s","arch":"%s","files":[{"path":"Sail.exe","size":%d,"sha256":"%s"}]}`+"\n", ver, ed, arch, len(exe), hex.EncodeToString(h[:])))
}

func sign(priv ed25519.PrivateKey, mf []byte) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, updateSignedMessage(mf))) + "\n"
}

func szip(t *testing.T, entries [][2]string) string {
	p := filepath.Join(t.TempDir(), "u.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	for _, e := range entries {
		w, _ := zw.Create(e[0])
		w.Write([]byte(e[1]))
	}
	zw.Close()
	f.Close()
	return p
}

func TestAuditSigVerifier(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	pub2, priv2, _ := ed25519.GenerateKey(rand.Reader)
	exe := peStub("x64")
	mf := sman("0.7.2", "guest", "x64", exe)
	good := [][2]string{{"Sail.exe", string(exe)}, {"update-manifest.json", string(mf)}, {"update-manifest.sig", sign(priv, mf)}}
	v := func(name string, entries [][2]string, keys []ed25519.PublicKey, have, ed, arch string, ok bool) {
		t.Helper()
		_, e := verifyUpdateCore(szip(t, entries), have, ed, arch, keys)
		if (e == nil) != ok {
			t.Errorf("%s: err=%v wantOK=%v", name, e, ok)
		}
	}
	keys := []ed25519.PublicKey{pub}
	v("good", good, keys, "0.7.1", "guest", "x64", true)
	v("second key in list", good, []ed25519.PublicKey{pub2, pub}, "0.7.1", "guest", "x64", true)
	v("empty keys (production state)", good, nil, "0.7.1", "guest", "x64", false)
	v("only malformed keys", good, []ed25519.PublicKey{nil, pub[:5]}, "0.7.1", "guest", "x64", false)
	v("malformed + good", good, []ed25519.PublicKey{pub[:5], pub}, "0.7.1", "guest", "x64", true)
	v("wrong key", good, []ed25519.PublicKey{pub2}, "0.7.1", "guest", "x64", false)
	v("no sig", good[:2], keys, "0.7.1", "guest", "x64", false)
	// tamper manifest: version bump, edition, arch, hash
	for _, c := range []struct{ n, from, to string }{{"version", `"0.7.2"`, `"0.9.0"`}, {"edition", `"guest"`, `"owner"`}, {"extra newline", "\n", "\n\n"}, {"space", `"name":"sail`, `"name": "sail`}} {
		m2 := strings.Replace(string(mf), c.from, c.to, 1)
		v("tampered manifest "+c.n, [][2]string{{"Sail.exe", string(exe)}, {"update-manifest.json", m2}, {"update-manifest.sig", sign(priv, mf)}}, keys, "0.7.1", map[string]string{"edition": "owner"}[c.n]+"guest"[:0]+"guest", "x64", false)
	}
	// swap program (same size, different bytes)
	exe2 := peStub("x64")
	exe2[100] = 7
	v("swapped program", [][2]string{{"Sail.exe", string(exe2)}, {"update-manifest.json", string(mf)}, {"update-manifest.sig", sign(priv, mf)}}, keys, "0.7.1", "guest", "x64", false)
	// signature from another manifest (owner edition) pasted onto guest manifest
	mo := sman("0.7.2", "owner", "x64", exe)
	v("sig swapped from owner manifest", [][2]string{{"Sail.exe", string(exe)}, {"update-manifest.json", string(mf)}, {"update-manifest.sig", sign(priv, mo)}}, keys, "0.7.1", "guest", "x64", false)
	// signed for the wrong target
	v("valid but for other arch", good, keys, "0.7.1", "guest", "x86", false)
	v("valid but other edition", good, keys, "0.7.1", "owner", "x64", false)
	// signed older / equal / downgrade
	for _, ver := range []string{"0.7.1", "0.7.0", "0.6.9"} {
		m := sman(ver, "guest", "x64", exe)
		v("signed "+ver+" vs installed 0.7.1", [][2]string{{"Sail.exe", string(exe)}, {"update-manifest.json", string(m)}, {"update-manifest.sig", sign(priv, m)}}, keys, "0.7.1", "guest", "x64", false)
	}
	// signature encodings
	_, _ = priv2, pub2
	sg := sign(priv, mf)
	v("sig with CRLF", [][2]string{{"Sail.exe", string(exe)}, {"update-manifest.json", string(mf)}, {"update-manifest.sig", strings.TrimSpace(sg) + "\r\n"}}, keys, "0.7.1", "guest", "x64", true)
	v("sig not base64", [][2]string{{"Sail.exe", string(exe)}, {"update-manifest.json", string(mf)}, {"update-manifest.sig", "!!!!"}}, keys, "0.7.1", "guest", "x64", false)
	v("sig truncated", [][2]string{{"Sail.exe", string(exe)}, {"update-manifest.json", string(mf)}, {"update-manifest.sig", sg[:40]}}, keys, "0.7.1", "guest", "x64", false)
	v("sig oversize", [][2]string{{"Sail.exe", string(exe)}, {"update-manifest.json", string(mf)}, {"update-manifest.sig", strings.Repeat("A", 2000)}}, keys, "0.7.1", "guest", "x64", false)
	v("dup sig", append(append([][2]string{}, good...), [2]string{"update-manifest.sig", sg}), keys, "0.7.1", "guest", "x64", false)
	v("extra file", append(append([][2]string{}, good...), [2]string{"readme.txt", "x"}), keys, "0.7.1", "guest", "x64", false)
	// manifest trailing bytes signed by the holder of the key: json trailing rules apply after signature
	mt := append(append([]byte{}, mf...), []byte("}")...)
	v("signed manifest with trailing brace", [][2]string{{"Sail.exe", string(exe)}, {"update-manifest.json", string(mt)}, {"update-manifest.sig", sign(priv, mt)}}, keys, "0.7.1", "guest", "x64", false)
	// duplicate JSON keys (signed): Go takes the last value
	md := []byte(strings.Replace(string(mf), `"version":"0.7.2"`, `"version":"0.1.0","version":"0.7.2"`, 1))
	_, e := verifyUpdateCore(szip(t, [][2]string{{"Sail.exe", string(exe)}, {"update-manifest.json", string(md)}, {"update-manifest.sig", sign(priv, md)}}), "0.7.1", "guest", "x64", keys)
	t.Logf("signed manifest with duplicate version keys (0.1.0 then 0.7.2) accepted=%v (last key wins; other parsers may read the first)", e == nil)
}

func TestAuditSigProductionRootEmptyAndNoBypass(t *testing.T) {
	if len(updatePublisherKeys) != 0 {
		t.Fatal("production trust root not empty")
	}
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	exe := peStub("x64")
	mf := sman("0.7.2", "guest", "x64", exe)
	p := szip(t, [][2]string{{"Sail.exe", string(exe)}, {"update-manifest.json", string(mf)}, {"update-manifest.sig", sign(priv, mf)}})
	if _, e := verifyUpdateTrusted(p, "0.7.1", "guest", "x64"); e == nil {
		t.Fatal("production verifier accepted a signature with an empty trust root")
	}
	// the unsigned API: still exists and accepts an unsigned ZIP (unwired). Record it.
	un := szip(t, [][2]string{{"Sail.exe", string(exe)}, {"update-manifest.json", string(mf)}})
	_, e := verifyUpdateZip(un, "0.7.1", "guest", "x64")
	t.Logf("FINDING: verifyUpdateZip (no signature) still exists and accepts unsigned ZIP=%v; it ignores update-manifest.sig entirely. Unwired today; any future caller that picks it instead of verifyUpdateTrusted bypasses authenticity", e == nil)
	// and a bogus signature is ignored by the unsigned path
	bad := szip(t, [][2]string{{"Sail.exe", string(exe)}, {"update-manifest.json", string(mf)}, {"update-manifest.sig", "garbage"}})
	_, e = verifyUpdateZip(bad, "0.7.1", "guest", "x64")
	t.Logf("unsigned API with an INVALID signature present still accepts=%v", e == nil)
	// nothing in non-test code references them
}

// Installed filename collision: a download whose final path is an existing program file.
func TestAuditPkg3DownloadCollidesWithProgramOrData(t *testing.T) {
	o := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("DOWNLOADED-BYTES")) }))
	defer o.Close()
	for _, c := range []struct{ name, file string }{{"Sail.exe", "Sail.exe"}, {"unins000.exe", "unins000.exe"}, {"state.json", "state.json"}} {
		a := testApp(t)
		a.vtTestAllowPrivate = true
		dir := t.TempDir()
		if c.file == "state.json" {
			dir = a.dir
		}
		fp := filepath.Join(dir, c.file)
		if c.file != "state.json" {
			os.WriteFile(fp, []byte("ORIGINAL-INSTALLED-FILE"), 0600)
		}
		before, _ := os.ReadFile(fp)
		if e := a.applySettings(dir, 0, 4, nil, nil, nil); e != nil {
			t.Fatal(e)
		}
		j := &Job{ID: "c", URL: o.URL + "/x", Name: c.name, Status: "queued", Running: true, Folder: dir, Total: -1, QueueID: "main"}
		a.state.Jobs = []*Job{j}
		a.download(context.Background(), j)
		after, _ := os.ReadFile(fp)
		t.Logf("folder=install-like dir, name=%-13s status=%-10s error=%q file changed=%v", c.name, j.Status, j.Error, string(before) != string(after))
		if c.file == "state.json" {
			if strings.Contains(string(after), "DOWNLOADED-BYTES") {
				t.Errorf("DEFECT: download overwrote state.json")
			}
		} else if string(before) != string(after) {
			t.Errorf("DEFECT: download overwrote %s", c.file)
		}
	}
}
