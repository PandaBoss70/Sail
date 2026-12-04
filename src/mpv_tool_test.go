package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMpvReleaseSelection(t *testing.T) {
	d := "sha256:" + strings.Repeat("ab", 32)
	base := "https://github.com/shinchiro/mpv-winbuild-cmake/releases/download/"
	raw := []toolProviderRelease{{Tag: "20261111", Page: "p", Assets: []toolReleaseAsset{
		{Name: "mpv-dev-x86_64-20261111-git-bcde6b93cc.7z", URL: base + "20261111/a", Digest: d, Size: 5},
		{Name: "mpv-x86_64-v3-20261111-git-bcde6b93cc.7z", URL: base + "20261111/b", Digest: d, Size: 5},
		{Name: "mpv-x86_64-20261111-git-bcde6b93cc.7z", URL: base + "20261111/c", Digest: d, Size: 5},
	}}, {Tag: "20261110", Assets: []toolReleaseAsset{{Name: "mpv-x86_64-20261110-git-a61f6c3abd.7z", URL: "https://evil.example/x", Digest: d, Size: 5}}}}
	got := selectToolReleases("mpv", raw)
	if len(got) != 1 || got[0].Version != "20261111" || !strings.HasSuffix(got[0].URL, "/c") {
		t.Fatalf("got %+v", got)
	}
	if m := mpvCommitRe.FindStringSubmatch(got[0].Asset); m == nil || m[1] != "bcde6b93cc" {
		t.Fatal("commit not parsed")
	}
}

func TestMpvNoticeNamesLicense(t *testing.T) {
	n := mpvLicenseNotice(ToolRelease{Version: "20261111", Asset: "a.7z", SHA256: "h", Page: "p"}, "bcde6b93cc")
	for _, w := range []string{"GNU General Public License", "version 3", "bcde6b93cc", "no LGPL variant"} {
		if !strings.Contains(n, w) {
			t.Fatalf("notice lacks %q", w)
		}
	}
}

func make7z(t *testing.T, dir, archive string, files map[string]string) {
	t.Helper()
	if _, err := exec.LookPath("7z"); err != nil {
		t.Skip("7z not installed")
	}
	src := filepath.Join(dir, "src")
	for n, c := range files {
		p := filepath.Join(src, filepath.FromSlash(n))
		os.MkdirAll(filepath.Dir(p), 0700)
		os.WriteFile(p, []byte(c), 0600)
	}
	cmd := exec.Command("7z", "a", archive, "./*")
	cmd.Dir = src
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("7z: %v %s", err, out)
	}
}

func TestExtractMpv7zOnlyTakesMpvExe(t *testing.T) {
	dir := t.TempDir()
	arc := filepath.Join(dir, "m.7z")
	make7z(t, dir, arc, map[string]string{"mpv.exe": "MZ-fake-exe", "d3dcompiler_43.dll": "dll", "installer/updater.ps1": "x", "doc/manual.pdf": "p"})
	out := filepath.Join(dir, "out.exe")
	if err := extractMpv7z(context.Background(), arc, out); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	if string(b) != "MZ-fake-exe" {
		t.Fatalf("content %q", b)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 3 { // m.7z, src, out.exe
		t.Fatalf("unexpected files: %v", entries)
	}
}

func TestExtractMpv7zMissingAndNested(t *testing.T) {
	dir := t.TempDir()
	arc := filepath.Join(dir, "m.7z")
	make7z(t, dir, arc, map[string]string{"sub/mpv.exe": "x", "other.exe": "y"})
	if err := extractMpv7z(context.Background(), arc, filepath.Join(dir, "o.exe")); err == nil {
		t.Fatal("a nested mpv.exe must not be taken")
	}
	if err := extractMpv7z(context.Background(), filepath.Join(dir, "none.7z"), filepath.Join(dir, "o2.exe")); err == nil {
		t.Fatal("missing archive must fail")
	}
}

// Optional: SAIL_MPV_REAL_7Z=/path/mpv-x86_64-....7z checks the real shinchiro archive (BCJ2 + LZMA2).
func TestExtractMpv7zRealArchive(t *testing.T) {
	arc := os.Getenv("SAIL_MPV_REAL_7Z")
	if arc == "" {
		t.Skip("no real archive")
	}
	out := filepath.Join(t.TempDir(), "mpv.exe")
	if err := extractMpv7z(context.Background(), arc, out); err != nil {
		t.Fatal(err)
	}
	if err := validateToolPE(out); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(out)
	t.Logf("mpv.exe %d bytes", st.Size())
}

func TestMpvIsListedWithTheOtherTools(t *testing.T) {
	s := localToolStatusesFor(context.Background(), nil)
	var found *ToolStatus
	for i := range s {
		if s[i].ID == "mpv" {
			found = &s[i]
		}
	}
	if found == nil || found.Name != "mpv" || found.Error == "" && mpvInstalledVersion() == "" {
		t.Fatalf("mpv missing from the tool list: %+v", s)
	}
	toolProgressBegin([]string{"yt-dlp"}, map[string]int64{"yt-dlp": 10})
	toolProgressAppend("mpv", "mpv", 100)
	toolProgressAdd("mpv", 50)
	v := toolProgressSnapshot()
	if len(v.Tools) != 2 || v.Tools[1].ID != "mpv" || v.Tools[1].Done != 50 || v.Total != 110 {
		t.Fatalf("progress list %+v", v)
	}
}
