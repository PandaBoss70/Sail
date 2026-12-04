package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var mpvTestRel = ToolRelease{Version: "20261201", Asset: "mpv-x86_64-20261201-git-abcdef1.7z", URL: "https://github.com/shinchiro/mpv-winbuild-cmake/releases/download/20261201/mpv-x86_64-20261201-git-abcdef1.7z", SHA256: strings.Repeat("b", 64), Size: 10}

func fakeMpvPrepare(rel ToolRelease) func(context.Context, string, string) error {
	return func(_ context.Context, _ string, p string) error {
		if e := os.WriteFile(filepath.Join(p, "mpv.exe"), testPE64(), 0600); e != nil {
			return e
		}
		return finishMpvPackage(rel, "abcdef1", p, []byte("GPL"), []byte("Copyright"))
	}
}

func withMpvRoot(t *testing.T, root string) {
	old := mpvRoot
	mpvRoot = root
	t.Cleanup(func() { mpvRoot = old })
}

func installTestYtdlp(t *testing.T, r *ToolRegistry) string {
	t.Helper()
	rel := ToolRelease{Version: "2026.11.01", URL: "https://github.com/yt-dlp/yt-dlp/releases/download/2026.11.01/yt-dlp.exe", SHA256: strings.Repeat("c", 64), Size: 10}
	id, e := r.installPackageWith(context.Background(), "yt-dlp", rel, func(_ context.Context, _ string, rl ToolRelease, _ string, dest string) error {
		os.Mkdir(dest, 0700)
		os.WriteFile(filepath.Join(dest, "yt-dlp.exe"), testPE64(), 0600)
		os.WriteFile(filepath.Join(dest, "license"), []byte("L"), 0600)
		return writeToolPackageReceipt("yt-dlp", rl, dest)
	})
	if e != nil {
		t.Fatal(e)
	}
	return id
}

func TestMpvRegistryInstallSelectVerify(t *testing.T) {
	root := t.TempDir()
	withMpvRoot(t, root)
	if _, ok := mpvRegistryInstalled(); ok {
		t.Fatal("selected before install")
	}
	if e := installMpvToRegistryWith(context.Background(), root, mpvTestRel, fakeMpvPrepare(mpvTestRel)); e != nil {
		t.Fatal(e)
	}
	exe, e := verifyMpvSelected(root)
	if e != nil {
		t.Fatal(e)
	}
	if want := filepath.Join(root, "packages", "mpv", mpvTestRel.SHA256, "mpv.exe"); exe != want || mpvPath() != want {
		t.Fatal(exe, mpvPath())
	}
	if mpvInstalledVersion() != "20261201" {
		t.Fatal(mpvInstalledVersion())
	}
	if mpvPlayerDir() != filepath.Join(root, "mpv-player") {
		t.Fatal(mpvPlayerDir())
	}
	if mpvCheckBeforeLaunch() != nil {
		t.Fatal("launch check failed on a good package")
	}
	if _, e := os.Stat(filepath.Join(root, "active.json")); !os.IsNotExist(e) {
		t.Fatal("mpv touched active.json")
	}
	// Installing the same release again keeps it selected and changes nothing.
	if e := installMpvToRegistryWith(context.Background(), root, mpvTestRel, func(context.Context, string, string) error { t.Fatal("reinstalled a good package"); return nil }); e != nil {
		t.Fatal(e)
	}
}

func TestMpvRegistryDetectsDamageAndExtraFiles(t *testing.T) {
	root := t.TempDir()
	withMpvRoot(t, root)
	if e := installMpvToRegistryWith(context.Background(), root, mpvTestRel, fakeMpvPrepare(mpvTestRel)); e != nil {
		t.Fatal(e)
	}
	dir := mpvPackageDir(root, mpvTestRel.SHA256)
	os.WriteFile(filepath.Join(dir, "extra.dll"), []byte("x"), 0600)
	if _, e := verifyMpvSelected(root); e == nil || mpvCheckBeforeLaunch() == nil {
		t.Fatal("extra file accepted")
	}
	os.Remove(filepath.Join(dir, "extra.dll"))
	os.WriteFile(filepath.Join(dir, "mpv-notice.txt"), []byte("changed"), 0600)
	if _, e := verifyMpvSelected(root); e == nil {
		t.Fatal("changed file accepted")
	}
	// Installing again replaces the damaged folder (moved aside, not deleted) with a fresh verified one.
	if e := installMpvToRegistryWith(context.Background(), root, mpvTestRel, fakeMpvPrepare(mpvTestRel)); e != nil {
		t.Fatal(e)
	}
	if _, e := verifyMpvSelected(root); e != nil {
		t.Fatal(e)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "packages", "mpv"))
	aside := 0
	for _, en := range entries {
		if strings.HasPrefix(en.Name(), ".damaged-") {
			aside++
		}
	}
	if aside != 1 {
		t.Fatal("damaged folder not kept aside", entries)
	}
}

func TestMpvRegistryFailedInstallKeepsOldSelection(t *testing.T) {
	root := t.TempDir()
	withMpvRoot(t, root)
	installMpvToRegistryWith(context.Background(), root, mpvTestRel, fakeMpvPrepare(mpvTestRel))
	next := mpvTestRel
	next.SHA256, next.Version = strings.Repeat("d", 64), "20261202"
	bad := func(_ context.Context, _ string, p string) error {
		os.WriteFile(filepath.Join(p, "mpv.exe"), []byte("not a program"), 0600)
		return finishMpvPackage(next, "abcdef1", p, []byte("G"), []byte("C"))
	}
	if e := installMpvToRegistryWith(context.Background(), root, next, bad); e == nil {
		t.Fatal("bad exe accepted")
	}
	if s, ok := mpvRegistryInstalled(); !ok || s.Version != "20261201" {
		t.Fatal("selection changed", s)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "packages", "mpv"))
	if len(entries) != 1 {
		t.Fatal("stage or bad package left", entries)
	}
	if e := installMpvToRegistryWith(context.Background(), root, ToolRelease{Version: "20261201", URL: "https://example.com/x.7z", SHA256: strings.Repeat("e", 64), Size: 5}, fakeMpvPrepare(mpvTestRel)); e == nil {
		t.Fatal("untrusted URL accepted")
	}
}

func TestMpvLegacyLooseInstallStillWorks(t *testing.T) {
	withMpvRoot(t, "")
	if _, ok := mpvRegistryInstalled(); ok {
		t.Fatal("registry reported with no root")
	}
	if filepath.Base(mpvPath()) != "mpv" && filepath.Base(mpvPath()) != "mpv.exe" {
		t.Fatal(mpvPath())
	}
	if mpvCheckBeforeLaunch() != nil {
		t.Fatal("legacy install must not be blocked")
	}
	// A root with no selection (an old install that was not moved yet) keeps using the loose copy.
	withMpvRoot(t, t.TempDir())
	if filepath.Dir(mpvPath()) != filepath.Dir(toolPath("mpv")) {
		t.Fatal("did not fall back", mpvPath())
	}
}

// The other tools must behave exactly the same with or without mpv in the registry folder, and the reverse.
func TestMpvDoesNotChangeOtherToolsAndTheReverse(t *testing.T) {
	snapshot := func(root string) map[string]string {
		out := map[string]string{}
		filepath.Walk(filepath.Join(root, "packages"), func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() && !strings.Contains(p, string(filepath.Separator)+"mpv"+string(filepath.Separator)) {
				rel, _ := filepath.Rel(root, p)
				h, _ := toolFileHash(p)
				if filepath.Base(p) == "receipt.dpapi" {
					// Sealed receipts differ per write (random nonce on darwin), so compare the plaintext.
					if raw, e := os.ReadFile(p); e == nil {
						if pt, e := unprotectLocal(raw); e == nil {
							sum := sha256.Sum256(pt)
							h = hex.EncodeToString(sum[:])
						}
					}
				}
				out[rel] = h
			}
			return nil
		})
		return out
	}
	run := func(withMpv bool) (map[string]string, []byte, ManagedToolSelection) {
		root := t.TempDir()
		withMpvRoot(t, root)
		r, e := openToolRegistry(root)
		if e != nil {
			t.Fatal(e)
		}
		denoID := installTestDeno(t, r, ToolRelease{Version: "v2.9.8", URL: "https://github.com/denoland/deno/releases/download/v2.9.8/deno.zip", SHA256: strings.Repeat("a", 64), Size: 10})
		ytID := installTestYtdlp(t, r)
		if withMpv {
			if e := installMpvToRegistryWith(context.Background(), root, mpvTestRel, fakeMpvPrepare(mpvTestRel)); e != nil {
				t.Fatal(e)
			}
		}
		if e := r.switchSelection(ManagedToolSelection{"deno": denoID, "yt-dlp": ytID}); e != nil {
			t.Fatal(e)
		}
		// A restart: the strict open and the verified acquire must pass with mpv present.
		r2, e := openToolRegistry(root)
		if e != nil {
			t.Fatal(e)
		}
		sel, release, e := r2.acquireVerified()
		if e != nil {
			t.Fatal(e)
		}
		release()
		b, _ := os.ReadFile(filepath.Join(root, "active.json"))
		if withMpv {
			if _, e := verifyMpvSelected(root); e != nil {
				t.Fatal(e)
			}
		}
		return snapshot(root), b, sel
	}
	s1, a1, sel1 := run(false)
	s2, a2, sel2 := run(true)
	if !reflect.DeepEqual(s1, s2) || string(a1) != string(a2) || !reflect.DeepEqual(sel1, sel2) {
		t.Fatal("other tools differ when mpv is installed", s1, s2, string(a1), string(a2))
	}
	if _, bad := sel2["mpv"]; bad {
		t.Fatal("mpv entered the shared selection")
	}
	e1, e2 := validateManagedToolSelection(sel1, false), validateManagedToolSelection(sel2, false)
	if e1 == nil || e2 == nil || e1.Error() != e2.Error() {
		t.Fatal("selection check changed", e1, e2)
	}
	if validateManagedToolSelection(map[string]string{"yt-dlp": "a", "deno": "b", "ffmpeg": "c", "mpv": "d"}, false) == nil {
		t.Fatal("mpv accepted in the shared selection")
	}
}

func TestMpvAndOtherToolsFailIndependently(t *testing.T) {
	root := t.TempDir()
	withMpvRoot(t, root)
	r, _ := openToolRegistry(root)
	denoID := installTestDeno(t, r, ToolRelease{Version: "v2.9.8", URL: "https://github.com/denoland/deno/releases/download/v2.9.8/deno.zip", SHA256: strings.Repeat("a", 64), Size: 10})
	if e := r.switchSelection(ManagedToolSelection{"deno": denoID}); e != nil {
		t.Fatal(e)
	}
	installMpvToRegistryWith(context.Background(), root, mpvTestRel, fakeMpvPrepare(mpvTestRel))
	// Damaged mpv: the other tools still open and verify.
	os.WriteFile(filepath.Join(mpvPackageDir(root, mpvTestRel.SHA256), "mpv.exe"), []byte("MZ"), 0600)
	r2, e := openToolRegistry(root)
	if e != nil {
		t.Fatal(e)
	}
	if _, rel, e := r2.acquireVerified(); e != nil {
		t.Fatal(e)
	} else {
		rel()
	}
	if mpvCheckBeforeLaunch() == nil {
		t.Fatal("damaged mpv launched")
	}
	// Restoring bundled tools resets only the shared selection; mpv stays selected.
	a := &App{dir: filepath.Dir(root)}
	_ = a
	if e := r2.switchSelection(ManagedToolSelection{}); e != nil {
		t.Fatal(e)
	}
	if _, ok := mpvRegistryInstalled(); !ok {
		t.Fatal("shared reset removed mpv")
	}
	// Damaged deno: mpv is unaffected.
	installMpvToRegistryWith(context.Background(), root, mpvTestRel, fakeMpvPrepare(mpvTestRel))
	os.WriteFile(filepath.Join(root, "packages", "deno", denoID, "deno.exe"), []byte("MZ"), 0600)
	if _, e := verifyMpvSelected(root); e != nil {
		t.Fatal("mpv affected by a damaged deno", e)
	}
}
