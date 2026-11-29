package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestToolReleaseCatalogTrustBoundaries(t *testing.T) {
	valid := toolProviderRelease{Tag: "2026.11.23", Page: "https://github.com/yt-dlp/yt-dlp/releases/tag/2026.11.23", Assets: []toolReleaseAsset{{Name: "yt-dlp.exe", URL: "https://github.com/yt-dlp/yt-dlp/releases/download/2026.11.23/yt-dlp.exe", Digest: "sha256:" + strings.Repeat("a", 64), Size: 123}}}
	if rs := selectToolReleases("yt-dlp", []toolProviderRelease{valid}); len(rs) != 1 || rs[0].SHA256 != strings.Repeat("a", 64) {
		t.Fatal(rs)
	}
	for _, bad := range []string{"https://evil.test/yt-dlp.exe", "http://github.com/yt-dlp/yt-dlp/releases/download/a/yt-dlp.exe", "https://github.com.evil.test/yt-dlp/yt-dlp/releases/download/a/yt-dlp.exe", "https://github.com/other/repo/releases/download/a/yt-dlp.exe", "https://x@github.com/yt-dlp/yt-dlp/releases/download/a/yt-dlp.exe"} {
		v := valid
		v.Assets = append([]toolReleaseAsset(nil), valid.Assets...)
		v.Assets[0].URL = bad
		if len(selectToolReleases("yt-dlp", []toolProviderRelease{v})) != 0 {
			t.Fatal(bad)
		}
	}
	for _, field := range []string{"draft", "prerelease", "hash", "size", "name"} {
		v := valid
		v.Assets = append([]toolReleaseAsset(nil), valid.Assets...)
		switch field {
		case "draft":
			v.Draft = true
		case "prerelease":
			v.Prerelease = true
		case "hash":
			v.Assets[0].Digest = "sha256:bad"
		case "size":
			v.Assets[0].Size = 0
		case "name":
			v.Assets[0].Name = "yt-dlp_x86.exe"
		}
		if len(selectToolReleases("yt-dlp", []toolProviderRelease{v})) != 0 {
			t.Fatal(field)
		}
	}
	if !toolReleaseAssetMatches("ffmpeg", "ffmpeg-9.1-full_build-shared.zip") || toolReleaseAssetMatches("ffmpeg", "ffmpeg-9.1-full_build.zip") {
		t.Fatal("bundle boundary")
	}
}
func TestToolAPIRequiresOriginAndHeader(t *testing.T) {
	a := testApp(t)
	for _, tc := range []struct{ header, origin string }{{"", ""}, {"1", "https://evil.test"}} {
		r := httptest.NewRequest(http.MethodPost, "http://"+a.host+"/tools", strings.NewReader(`{"Action":"status"}`))
		r.Header.Set("X-Sail", tc.header)
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		a.toolsAPI(w, r)
		if w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
}
func TestToolStatusMissingAndNoInstall(t *testing.T) {
	t.Setenv("SAIL_VIDEO_TOOLS", t.TempDir())
	statuses := localToolStatuses(context.Background())
	if len(statuses) != 4 {
		t.Fatal(statuses)
	}
	for _, s := range statuses {
		if s.Error != "Not installed" {
			t.Fatal(s)
		}
	}
	b, _ := json.Marshal(statuses)
	if len(b) == 0 {
		t.Fatal("empty status")
	}
}
func TestToolProbeBoundActualChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix controlled child fixture")
	}
	var output toolProbeBuffer
	cmd := exec.Command("sh", "-c", "head -c 20000000 /dev/zero")
	cmd.Stdout = &output
	if e := cmd.Run(); e == nil {
		t.Fatal("oversize child accepted")
	}
	if output.data.Len() > 65536 {
		t.Fatal("probe buffer overflow", output.data.Len())
	}
}
