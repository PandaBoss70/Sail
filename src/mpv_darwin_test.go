//go:build darwin

package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestSelectMacMpvAssetArmIntel(t *testing.T) {
	names := []string{
		"mpv-v0.42.0-macos-15-arm.zip", "mpv-v0.42.0-macos-15-arm.zip.asc",
		"mpv-v0.42.0-macos-15-intel.zip", "mpv-v0.42.0-macos-26-arm.zip", "mpv-v0.42.0-x86_64-pc-windows-msvc.zip",
	}
	if got, err := selectMacMpvAsset(names, "0.42.0", true); err != nil || got != "mpv-v0.42.0-macos-15-arm.zip" {
		t.Fatalf("arm: %q %v", got, err)
	}
	if got, err := selectMacMpvAsset(names, "v0.42.0", false); err != nil || got != "mpv-v0.42.0-macos-15-intel.zip" {
		t.Fatalf("intel: %q %v", got, err)
	}
}

func TestSelectMacMpvAssetMissing(t *testing.T) {
	names := []string{"mpv-v0.41.0-macos-14-arm.zip", "mpv-v0.41.0-macos-26-arm.zip", "mpv-v0.41.0-macos-15-arm.zip.asc"}
	if got, err := selectMacMpvAsset(names, "0.41.0", true); err == nil {
		t.Fatalf("picked %q", got)
	}
	if got, err := selectMacMpvAsset([]string{"mpv-v0.42.0-macos-15-arm.zip"}, "0.41.0", true); err == nil {
		t.Fatalf("picked another version: %q", got)
	}
}

// goodMacMpvTree builds root/mpv.app with an internal relative symlink and one licence file.
func goodMacMpvTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	app := filepath.Join(root, "mpv.app", "Contents")
	for _, d := range []string{"MacOS/lib", "Frameworks", "Resources"} {
		if err := os.MkdirAll(filepath.Join(app, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(app, "MacOS", "mpv"), []byte("#!/bin/sh\necho mpv 0.42.0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Frameworks", "libx.dylib"), []byte("lib"), 0444); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../Frameworks/libx.dylib", filepath.Join(app, "MacOS", "lib", "libx.dylib")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "LICENSE.GPL"), []byte("GPL"), 0600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestValidateMacMpvTreeRejects(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(root string) error
		valid bool
	}{
		{"good tree", func(string) error { return nil }, true},
		{"symlink to /etc", func(root string) error {
			return os.Symlink("/etc", filepath.Join(root, "mpv.app", "Contents", "Resources", "etc"))
		}, false},
		{"symlink out of the app", func(root string) error {
			return os.Symlink("../../x", filepath.Join(root, "mpv.app", "Contents", "x"))
		}, false},
		{"link chain out of the app", func(root string) error {
			// Each link text looks inside, but x -> up/.. resolves to the folder above mpv.app.
			if err := os.Symlink("../..", filepath.Join(root, "mpv.app", "Contents", "MacOS", "up")); err != nil {
				return err
			}
			return os.Symlink("Contents/MacOS/up/..", filepath.Join(root, "mpv.app", "x"))
		}, false},
		{"dangling link", func(root string) error {
			return os.Symlink("Resources/missing", filepath.Join(root, "mpv.app", "Contents", "gone"))
		}, false},
		{"link to a folder inside the app", func(root string) error {
			return os.Symlink("../Resources", filepath.Join(root, "mpv.app", "Contents", "MacOS", "res"))
		}, true},
		{"extra evil.app", func(root string) error { return os.Mkdir(filepath.Join(root, "evil.app"), 0755) }, false},
		{"no licence", func(root string) error { return os.Remove(filepath.Join(root, "LICENSE.GPL")) }, false},
		{"top-level symlink as mpv.app", func(root string) error {
			other := t.TempDir()
			if err := os.Rename(filepath.Join(root, "mpv.app"), filepath.Join(other, "mpv.app")); err != nil {
				return err
			}
			return os.Symlink(filepath.Join(other, "mpv.app"), filepath.Join(root, "mpv.app"))
		}, false},
		{"Copyright and COPYING are licence files", func(root string) error {
			os.WriteFile(filepath.Join(root, "Copyright"), []byte("c"), 0600)
			return os.WriteFile(filepath.Join(root, "copying.txt"), []byte("c"), 0600)
		}, true},
	}
	for _, c := range cases {
		root := goodMacMpvTree(t)
		if err := c.edit(root); err != nil {
			t.Fatalf("%s: setup: %v", c.name, err)
		}
		err := validateMacMpvTree(root)
		if c.valid && err != nil {
			t.Errorf("%s: rejected: %v", c.name, err)
		}
		if !c.valid && err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}

func TestMacTreeDigestChangesOnEdit(t *testing.T) {
	root := goodMacMpvTree(t)
	app := filepath.Join(root, "mpv.app")
	a, err := macTreeDigest(app)
	if err != nil || len(a) != 64 {
		t.Fatalf("%q %v", a, err)
	}
	if b, _ := macTreeDigest(app); b != a {
		t.Fatal("digest is not stable")
	}
	bin := filepath.Join(app, "Contents", "MacOS", "mpv")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho evil\n"), 0755); err != nil {
		t.Fatal(err)
	}
	b, _ := macTreeDigest(app)
	if b == a {
		t.Fatal("content change not seen")
	}
	os.Chmod(bin, 0700)
	if c, _ := macTreeDigest(app); c == b {
		t.Fatal("mode change not seen")
	}
	os.WriteFile(filepath.Join(app, "Contents", "Resources", "extra.lua"), []byte("x"), 0644)
	d, _ := macTreeDigest(app)
	os.Remove(filepath.Join(app, "Contents", "MacOS", "lib", "libx.dylib"))
	os.Symlink("../../Resources/extra.lua", filepath.Join(app, "Contents", "MacOS", "lib", "libx.dylib"))
	if e, _ := macTreeDigest(app); e == d {
		t.Fatal("symlink target change not seen")
	}
}

// withMacMpvEnv points the Mac mpv code at a temporary tools folder, a fake Keychain and stubbed system checks.
func withMacMpvEnv(t *testing.T, major int, existing map[string]bool) string {
	t.Helper()
	useFakeKeychain(t)
	tools := t.TempDir()
	oldRoot, oldMajor, oldExists := macToolsRoot, macOSMajor, macFileExists
	macToolsRoot = tools
	macOSMajor = func() int { return major }
	macFileExists = func(p string) bool {
		if existing[p] {
			return true
		}
		return strings.HasPrefix(p, tools) && oldExists(p)
	}
	t.Cleanup(func() { macToolsRoot, macOSMajor, macFileExists = oldRoot, oldMajor, oldExists })
	return tools
}

// installFakeMacMpv places a verified-looking install (tree + sealed receipt) for version.
func installFakeMacMpv(t *testing.T, tools, version string) string {
	t.Helper()
	src := goodMacMpvTree(t)
	dir := filepath.Join(tools, "mpv", version)
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(src, dir); err != nil {
		t.Fatal(err)
	}
	digest, err := macTreeDigest(filepath.Join(dir, "mpv.app"))
	if err != nil {
		t.Fatal(err)
	}
	if err := writeMacMpvReceipt(mpvMacReceipt{Version: version, ZipSHA256: strings.Repeat("a", 64), TreeSHA256: digest}); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "mpv.app", "Contents", "MacOS", "mpv")
}

func TestMpvMacPlayerPathOrder(t *testing.T) {
	brew, local := "/opt/homebrew/bin/mpv", "/usr/local/bin/mpv"
	t.Run("old macOS, nothing: the label", func(t *testing.T) {
		withMacMpvEnv(t, 14, nil)
		if p, ok, reason := mpvMacPlayerPath(); ok || p != "" || reason != mpvMacNeedsLabel {
			t.Fatalf("%q %v %q", p, ok, reason)
		}
	})
	t.Run("old macOS, /usr/local mpv", func(t *testing.T) {
		withMacMpvEnv(t, 14, map[string]bool{local: true})
		if p, ok, _ := mpvMacPlayerPath(); !ok || p != local {
			t.Fatalf("%q %v", p, ok)
		}
	})
	t.Run("Homebrew's Apple Silicon prefix first", func(t *testing.T) {
		withMacMpvEnv(t, 14, map[string]bool{local: true, brew: true})
		if p, ok, _ := mpvMacPlayerPath(); !ok || p != brew {
			t.Fatalf("%q %v", p, ok)
		}
	})
	t.Run("installed copy first on macOS 15", func(t *testing.T) {
		tools := withMacMpvEnv(t, 15, map[string]bool{brew: true})
		bin := installFakeMacMpv(t, tools, "v0.42.0")
		if p, ok, _ := mpvMacPlayerPath(); !ok || p != bin {
			t.Fatalf("installed copy: %q %v", p, ok)
		}
		if v := mpvMacInstalledVersion(); v != "v0.42.0" {
			t.Fatalf("version %q", v)
		}
		if err := verifyMacMpv(); err != nil {
			t.Fatal(err)
		}
		// The official build cannot run on macOS 14, so the same copy is skipped there.
		macOSMajor = func() int { return 14 }
		if p, ok, _ := mpvMacPlayerPath(); !ok || p != brew {
			t.Fatalf("old macOS with installed copy: %q %v", p, ok)
		}
		// A plain (unsealed) receipt is never trusted.
		macOSMajor = func() int { return 15 }
		plain, _ := json.Marshal(mpvMacReceipt{Version: "v0.42.0", ZipSHA256: strings.Repeat("a", 64), TreeSHA256: strings.Repeat("b", 64)})
		os.WriteFile(filepath.Join(tools, "mpv", "receipt.bin"), plain, 0600)
		if err := verifyMacMpv(); err == nil {
			t.Fatal("plain receipt accepted")
		}
		if p, _, _ := mpvMacPlayerPath(); p == bin {
			t.Fatal("unsealed receipt used")
		}
	})
	t.Run("macOS 15, nothing installed", func(t *testing.T) {
		withMacMpvEnv(t, 15, nil)
		if p, ok, reason := mpvMacPlayerPath(); ok || p != "" || reason != "Not installed" {
			t.Fatalf("%q %v %q", p, ok, reason)
		}
	})
}

func TestVerifyMacMpvSeesTampering(t *testing.T) {
	tools := withMacMpvEnv(t, 15, nil)
	bin := installFakeMacMpv(t, tools, "v0.42.0")
	if err := verifyMacMpv(); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(bin, []byte("#!/bin/sh\necho changed\n"), 0755)
	if err := verifyMacMpv(); err == nil {
		t.Fatal("changed binary passed")
	}
}

func TestInstallMpvDarwinRefusesOnOldMacOS(t *testing.T) {
	tools := withMacMpvEnv(t, 14, nil)
	old := macMpvFetchReleases
	macMpvFetchReleases = func(context.Context) ([]ToolRelease, error) { t.Fatal("fetched on macOS 14"); return nil, nil }
	defer func() { macMpvFetchReleases = old }()
	err := installMpvDarwin(context.Background(), "", false)
	if err == nil || err.Error() != "Needs macOS 15 or newer, or mpv installed with Homebrew" {
		t.Fatalf("%v", err)
	}
	if _, e := os.Stat(filepath.Join(tools, "mpv")); !os.IsNotExist(e) {
		t.Fatal("tools/mpv was created")
	}
}

func TestInstallMpvDarwinRejectsBadHash(t *testing.T) {
	tools := withMacMpvEnv(t, 15, nil)
	rel := ToolRelease{Version: "v0.42.0", Asset: "mpv-v0.42.0-macos-15-arm.zip", URL: "https://github.com/mpv-player/mpv/releases/download/v0.42.0/mpv-v0.42.0-macos-15-arm.zip", SHA256: strings.Repeat("0", 64), Page: "https://github.com/mpv-player/mpv/releases/tag/v0.42.0", Size: 11}
	oldF, oldD, oldC := macMpvFetchReleases, macMpvDownload, codesignVerify
	macMpvFetchReleases = func(context.Context) ([]ToolRelease, error) { return []ToolRelease{rel}, nil }
	macMpvDownload = func(_ context.Context, _ ToolRelease, dest string) error {
		return os.WriteFile(dest, []byte("not the zip"), 0600)
	}
	codesignVerify = func(string) error { t.Fatal("went on with an unverified archive"); return nil }
	defer func() { macMpvFetchReleases, macMpvDownload, codesignVerify = oldF, oldD, oldC }()
	err := installMpvDarwin(context.Background(), "", false)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("%v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(tools, "mpv"))
	if len(entries) != 0 {
		t.Fatalf("left behind: %v", entries)
	}
}

type tarEntry struct {
	name, link string
	typ        byte
	body       string
	pax        map[string]string
}

func makeTarGz(t *testing.T, path string, entries []tarEntry) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Linkname: e.link, Mode: 0755, Size: int64(len(e.body)), PAXRecords: e.pax}
		if e.pax != nil {
			h.Format = tar.FormatPAX
		}
		if e.typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			tw.Write([]byte(e.body))
		}
	}
	tw.Close()
	gz.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

var goodMpvTar = []tarEntry{
	{name: "mpv.app/", typ: tar.TypeDir},
	{name: "mpv.app/Contents/", typ: tar.TypeDir},
	{name: "mpv.app/Contents/MacOS/", typ: tar.TypeDir},
	{name: "mpv.app/Contents/MacOS/mpv", typ: tar.TypeReg, body: "#!/bin/sh\necho mpv v0.42.0\n"},
	{name: "mpv.app/Contents/Info.plist", typ: tar.TypeReg, body: "<plist/>"},
	{name: "mpv.app/Contents/MacOS/link", typ: tar.TypeSymlink, link: "../Info.plist"},
}

func TestExtractMacMpvTarballRejectsUnsafeEntries(t *testing.T) {
	bad := map[string][]tarEntry{
		"dot-dot":        {{name: "../evil", typ: tar.TypeReg, body: "x"}},
		"absolute":       {{name: "/tmp/evil", typ: tar.TypeReg, body: "x"}},
		"absolute link":  {{name: "mpv.app/", typ: tar.TypeDir}, {name: "mpv.app/l", typ: tar.TypeSymlink, link: "/etc"}},
		"through a link": {{name: "mpv.app/", typ: tar.TypeDir}, {name: "mpv.app/l", typ: tar.TypeSymlink, link: "../.."}, {name: "mpv.app/l/evil", typ: tar.TypeReg, body: "x"}},
		"device":         {{name: "mpv.app/dev", typ: tar.TypeChar}},
		"hard link":      {{name: "mpv.app/h", typ: tar.TypeLink, link: "mpv.app/x"}},
		"nested dot-dot": {{name: "mpv.app/../../evil", typ: tar.TypeReg, body: "x"}},
	}
	for name, entries := range bad {
		dir := t.TempDir()
		src := filepath.Join(dir, "mpv.tar.gz")
		makeTarGz(t, src, entries)
		if err := extractMacMpvTarball(context.Background(), src, filepath.Join(dir, "out")); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := os.Lstat(filepath.Join(filepath.Dir(dir), "evil")); err == nil {
			t.Errorf("%s: wrote outside", name)
		}
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "mpv.tar.gz")
	makeTarGz(t, src, goodMpvTar)
	out := filepath.Join(dir, "out")
	if err := extractMacMpvTarball(context.Background(), src, out); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(out, "mpv.app", "Contents", "MacOS", "mpv")); err != nil || st.Mode().Perm()&0100 == 0 {
		t.Fatalf("binary not extracted as executable: %v", err)
	}
	if l, _ := os.Readlink(filepath.Join(out, "mpv.app", "Contents", "MacOS", "link")); l != "../Info.plist" {
		t.Fatalf("link %q", l)
	}
	if err := validateMacMpvTreeWith(out, false); err != nil {
		t.Fatal(err)
	}
}

func TestMacMpvReleasesPicksThisCPUsStableBuild(t *testing.T) {
	old := realCPUIsArm
	defer func() { realCPUIsArm = old }()
	digest := "sha256:" + strings.Repeat("a", 64)
	asset := func(tag, name string) toolReleaseAsset {
		return toolReleaseAsset{Name: name, URL: "https://github.com/mpv-player/mpv/releases/download/" + tag + "/" + name, Digest: digest, Size: 100}
	}
	raw := []toolProviderRelease{
		{Tag: "git-release", Prerelease: true, Assets: []toolReleaseAsset{asset("git-release", "mpv-vgit-macos-15-arm.zip")}},
		{Tag: "v0.41.0", Assets: []toolReleaseAsset{asset("v0.41.0", "mpv-v0.41.0-macos-15-arm.zip"), asset("v0.41.0", "mpv-v0.41.0-macos-15-intel.zip")}},
		{Tag: "v0.42.0", Assets: []toolReleaseAsset{asset("v0.42.0", "mpv-v0.42.0-macos-15-arm.zip"), asset("v0.42.0", "mpv-v0.42.0-macos-15-intel.zip"),
			{Name: "mpv-v0.42.0-macos-15-intel.zip.asc", URL: "https://github.com/mpv-player/mpv/releases/download/v0.42.0/x.asc", Digest: digest, Size: 1}}},
		{Tag: "v0.43.0", Assets: []toolReleaseAsset{{Name: "mpv-v0.43.0-macos-15-arm.zip", URL: "https://example.com/mpv-v0.43.0-macos-15-arm.zip", Digest: digest, Size: 100}}},
	}
	realCPUIsArm = func() bool { return true }
	rs := macMpvReleases(raw)
	if len(rs) != 2 || rs[0].Version != "v0.42.0" || rs[0].Asset != "mpv-v0.42.0-macos-15-arm.zip" || rs[1].Version != "v0.41.0" {
		t.Fatalf("%+v", rs)
	}
	realCPUIsArm = func() bool { return false }
	if rs := macMpvReleases(raw); len(rs) != 2 || rs[0].Asset != "mpv-v0.42.0-macos-15-intel.zip" {
		t.Fatalf("%+v", rs)
	}
}

// The whole install with a fake release: zip checked, tarball unpacked, signature check called, licences written,
// quarantine cleared, receipt sealed, older release removed, and the copy verifies and is used.
func TestInstallMpvDarwinInstallsVerifiedCopy(t *testing.T) {
	tools := withMacMpvEnv(t, 15, nil)
	zipBody := makeMpvZip(t, map[string][]byte{"mpv.tar.gz": tarGzBytes(t, goodMpvTar), "__MACOSX/._mpv.tar.gz": []byte("AppleDouble")})
	sum := sha256.Sum256(zipBody)
	rel := ToolRelease{Version: "v0.42.0", Asset: "mpv-v0.42.0-macos-15-arm.zip", URL: "https://github.com/mpv-player/mpv/releases/download/v0.42.0/mpv-v0.42.0-macos-15-arm.zip", SHA256: hex.EncodeToString(sum[:]), Page: "https://github.com/mpv-player/mpv/releases/tag/v0.42.0", Size: int64(len(zipBody))}
	oldF, oldD, oldC, oldL := macMpvFetchReleases, macMpvDownload, codesignVerify, macMpvLicenseFetch
	defer func() {
		macMpvFetchReleases, macMpvDownload, codesignVerify, macMpvLicenseFetch = oldF, oldD, oldC, oldL
	}()
	macMpvFetchReleases = func(context.Context) ([]ToolRelease, error) { return []ToolRelease{rel}, nil }
	macMpvDownload = func(_ context.Context, _ ToolRelease, dest string) error {
		if err := os.WriteFile(dest, zipBody, 0600); err != nil {
			return err
		}
		return unix.Setxattr(dest, quarantineAttr, []byte(quarantineValue(time.Now())), 0)
	}
	signed := ""
	codesignVerify = func(app string) error {
		signed = app
		if _, err := unix.Lgetxattr(filepath.Join(app, "Contents", "MacOS", "mpv"), quarantineAttr, make([]byte, 64)); err == nil {
			t.Error("mpv is quarantined at the signature check")
		}
		return nil
	}
	macMpvLicenseFetch = func(_ context.Context, tag, name string) ([]byte, error) { return []byte(name + " at " + tag), nil }
	// An older release left from before goes once the new receipt is written.
	os.MkdirAll(filepath.Join(tools, "mpv", "v0.41.0", "mpv.app"), 0755)

	if err := installMpvDarwin(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	if filepath.Base(signed) != "mpv.app" {
		t.Fatalf("codesign not called on mpv.app: %q", signed)
	}
	dir := filepath.Join(tools, "mpv", "v0.42.0")
	for _, n := range []string{"LICENSE.GPL", "Copyright", "LICENSE-NOTICE.txt"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatal(n, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "LICENSE-NOTICE.txt")); !strings.Contains(string(b), rel.SHA256) || !strings.Contains(string(b), "GNU General Public License") {
		t.Fatalf("notice: %s", b)
	}
	if _, err := os.Lstat(filepath.Join(tools, "mpv", "v0.41.0")); !os.IsNotExist(err) {
		t.Fatal("older release kept")
	}
	if err := verifyMacMpv(); err != nil {
		t.Fatal(err)
	}
	r, err := readMacMpvReceipt()
	if err != nil || r.Version != "v0.42.0" || r.ZipSHA256 != rel.SHA256 {
		t.Fatalf("%+v %v", r, err)
	}
	if p, ok, _ := mpvMacPlayerPath(); !ok || p != filepath.Join(dir, "mpv.app", "Contents", "MacOS", "mpv") {
		t.Fatalf("%q %v", p, ok)
	}
	buf := make([]byte, 64)
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if _, e := unix.Lgetxattr(p, quarantineAttr, buf); e == nil {
			t.Errorf("quarantined: %s", p)
		}
		return nil
	})
	entries, _ := os.ReadDir(filepath.Join(tools, "mpv"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("left behind: %s", e.Name())
		}
	}
	// Installing the same release again does nothing.
	macMpvDownload = func(context.Context, ToolRelease, string) error { t.Fatal("downloaded again"); return nil }
	if err := installMpvDarwin(context.Background(), "", true); err != nil {
		t.Fatal(err)
	}
}

func TestClearQuarantineTree(t *testing.T) {
	root := goodMacMpvTree(t)
	bin := filepath.Join(root, "mpv.app", "Contents", "MacOS", "mpv")
	if err := unix.Setxattr(bin, quarantineAttr, []byte(quarantineValue(time.Now())), 0); err != nil {
		t.Skip("no extended attributes here:", err)
	}
	// A read-only file that is marked (mpv.app ships read-only libraries).
	lib := filepath.Join(root, "mpv.app", "Contents", "Frameworks", "libx.dylib")
	os.Chmod(lib, 0644)
	unix.Setxattr(lib, quarantineAttr, []byte("0081;0;Sail;"), 0)
	os.Chmod(lib, 0444)
	if err := clearQuarantineTree(root); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{bin, lib} {
		if _, err := unix.Lgetxattr(p, quarantineAttr, make([]byte, 64)); err == nil {
			t.Fatal("still quarantined:", p)
		}
	}
	if st, _ := os.Stat(lib); st.Mode().Perm() != 0444 {
		t.Fatalf("mode not restored: %o", st.Mode().Perm())
	}
}

// Non-program files inside an app are signed through com.apple.cs.* attributes, which the official tarball carries in
// PAX records; those come back, and nothing else does.
func TestExtractMacMpvTarballRestoresOnlyCodeSignatureXattrs(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "mpv.tar.gz")
	makeTarGz(t, src, []tarEntry{
		{name: "mpv.app/", typ: tar.TypeDir},
		{name: "mpv.app/._.gitkeep", typ: tar.TypeReg, body: "AppleDouble"},
		{name: "mpv.app/.gitkeep", typ: tar.TypeReg, pax: map[string]string{
			"SCHILY.xattr.com.apple.cs.CodeDirectory":     "\xfa\xde\x0c\x02raw",
			"LIBARCHIVE.xattr.com.apple.cs.CodeDirectory": "aWdub3JlZA",
			"LIBARCHIVE.xattr.com.apple.cs.CodeSignature": "c2ln",
			"SCHILY.xattr.com.apple.quarantine":           "0081;0;evil;",
			"SCHILY.xattr.com.example.other":              "x",
		}},
	})
	out := filepath.Join(dir, "out")
	if err := extractMacMpvTarball(context.Background(), src, out); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(out, "mpv.app", ".gitkeep")
	get := func(name string) (string, bool) {
		buf := make([]byte, 256)
		n, err := unix.Lgetxattr(p, name, buf)
		return string(buf[:max(n, 0)]), err == nil
	}
	if v, ok := get("com.apple.cs.CodeDirectory"); !ok || v != "\xfa\xde\x0c\x02raw" {
		t.Fatalf("CodeDirectory %q %v", v, ok)
	}
	if v, ok := get("com.apple.cs.CodeSignature"); !ok || v != "sig" {
		t.Fatalf("CodeSignature %q %v", v, ok)
	}
	if _, err := os.Lstat(filepath.Join(out, "mpv.app", "._.gitkeep")); err == nil {
		t.Fatal("AppleDouble entry extracted")
	}
	for _, n := range []string{"com.apple.quarantine", "com.example.other"} {
		if _, ok := get(n); ok {
			t.Fatalf("%s restored", n)
		}
	}
}

func tarGzBytes(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.tar.gz")
	makeTarGz(t, p, entries)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func makeMpvZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, b := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(b)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The zip is read with Go: only mpv.tar.gz is taken, __MACOSX metadata is ignored, anything else is refused, and a
// zip that holds mpv.app directly is refused rather than unpacked another way.
func TestExtractMacMpvZipTakesOnlyTheTarball(t *testing.T) {
	tgz := tarGzBytes(t, goodMpvTar)
	run := func(files map[string][]byte) (string, error) {
		dir := t.TempDir()
		z := filepath.Join(dir, "mpv.zip")
		os.WriteFile(z, makeMpvZip(t, files), 0600)
		out := filepath.Join(dir, "tree")
		return out, extractMacMpvZip(context.Background(), z, out)
	}
	out, err := run(map[string][]byte{"mpv.tar.gz": tgz, "__MACOSX/._mpv.tar.gz": []byte("meta")})
	if err != nil {
		t.Fatal(err)
	}
	if err := validateMacMpvTreeWith(out, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(out, "__MACOSX")); err == nil {
		t.Fatal("__MACOSX applied")
	}
	bad := map[string]map[string][]byte{
		"extra entry":         {"mpv.tar.gz": tgz, "evil.sh": []byte("x")},
		"traversal":           {"../mpv.tar.gz": tgz},
		"no tarball":          {"README": []byte("x")},
		"mpv.app directly":    {"mpv.app/Contents/MacOS/mpv": []byte("x")},
		"empty":               {},
		"tarball in a folder": {"x/mpv.tar.gz": tgz},
	}
	for name, files := range bad {
		if _, err := run(files); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := run(map[string][]byte{"mpv.app/Contents/MacOS/mpv": []byte("x")}); err == nil || !strings.Contains(err.Error(), "mpv.app") {
		t.Errorf("mpv.app directly: unclear error %v", err)
	}
}

// When the receipt cannot be sealed, a same-version folder that was set aside is put back.
func TestInstallMpvDarwinReceiptFailureRestoresOldFolder(t *testing.T) {
	tools := withMacMpvEnv(t, 15, nil)
	kc := useFakeKeychain(t)
	kc.failWith = errors.New("keychain locked")
	zipBody := makeMpvZip(t, map[string][]byte{"mpv.tar.gz": tarGzBytes(t, goodMpvTar)})
	sum := sha256.Sum256(zipBody)
	rel := ToolRelease{Version: "v0.42.0", Asset: "mpv-v0.42.0-macos-15-arm.zip", URL: "https://github.com/mpv-player/mpv/releases/download/v0.42.0/mpv-v0.42.0-macos-15-arm.zip", SHA256: hex.EncodeToString(sum[:]), Page: "https://github.com/mpv-player/mpv/releases/tag/v0.42.0", Size: int64(len(zipBody))}
	oldF, oldD, oldC, oldL := macMpvFetchReleases, macMpvDownload, codesignVerify, macMpvLicenseFetch
	defer func() {
		macMpvFetchReleases, macMpvDownload, codesignVerify, macMpvLicenseFetch = oldF, oldD, oldC, oldL
	}()
	macMpvFetchReleases = func(context.Context) ([]ToolRelease, error) { return []ToolRelease{rel}, nil }
	macMpvDownload = func(_ context.Context, _ ToolRelease, dest string) error { return os.WriteFile(dest, zipBody, 0600) }
	codesignVerify = func(string) error { return nil }
	macMpvLicenseFetch = func(_ context.Context, tag, name string) ([]byte, error) { return []byte(name), nil }
	// A same-version folder without a usable receipt (so it gets reinstalled and set aside first).
	old := filepath.Join(tools, "mpv", "v0.42.0")
	os.MkdirAll(old, 0755)
	os.WriteFile(filepath.Join(old, "marker"), []byte("old"), 0600)

	err := installMpvDarwin(context.Background(), "", false)
	if err == nil {
		t.Fatal("installed without a receipt")
	}
	if b, e := os.ReadFile(filepath.Join(old, "marker")); e != nil || string(b) != "old" {
		t.Fatalf("old folder not restored: %v", e)
	}
	entries, _ := os.ReadDir(filepath.Join(tools, "mpv"))
	for _, e := range entries {
		if e.Name() != "v0.42.0" {
			t.Errorf("left behind: %s", e.Name())
		}
	}
}

// Watch now and Stream only show the reason instead of a button only where no player can run and Sail cannot install
// one: macOS 13-14 without Homebrew's mpv. The page gets it from the state and from player-status.
func TestMpvMacBlockedReachesThePage(t *testing.T) {
	for _, c := range []struct {
		name     string
		major    int
		existing map[string]bool
		want     string
	}{
		{"macOS 14, nothing", 14, nil, mpvMacNeedsLabel},
		{"macOS 14, Homebrew mpv", 14, map[string]bool{"/opt/homebrew/bin/mpv": true}, ""},
		{"macOS 15, nothing (Sail installs it)", 15, nil, ""},
		{"unknown version, nothing", 0, nil, mpvMacNeedsLabel},
	} {
		t.Run(c.name, func(t *testing.T) {
			withMacMpvEnv(t, c.major, c.existing)
			if got := mpvMacBlocked(); got != c.want {
				t.Fatalf("got %q want %q", got, c.want)
			}
			a, e := newApp(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			for _, rq := range []struct{ path, body, key string }{{"state", "", "playerBlocked"}, {"torrents", `{"Action":"player-status"}`, "blocked"}} {
				method := "GET"
				if rq.body != "" {
					method = "POST"
				}
				r := httptest.NewRequest(method, "/"+a.token+"/"+rq.path, strings.NewReader(rq.body))
				r.Host = a.host
				r.Header.Set("X-Sail", "1")
				w := httptest.NewRecorder()
				a.handler(w, r)
				var m map[string]interface{}
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &m) != nil {
					t.Fatalf("%s: %d %s", rq.path, w.Code, w.Body.String())
				}
				if got, _ := m[rq.key].(string); got != c.want {
					t.Fatalf("%s %s: got %q want %q", rq.path, rq.key, got, c.want)
				}
			}
		})
	}
}
