package main

import (
	"strings"
	"testing"
)

func TestZZToolTrust(t *testing.T) {
	mk := func(tag, name, url string) toolProviderRelease {
		return toolProviderRelease{Tag: tag, Page: "p", Assets: []toolReleaseAsset{{Name: name, URL: url, Digest: "sha256:" + strings.Repeat("a", 64), Size: 10}}}
	}
	u := "https://github.com/denoland/deno/releases/download/x/deno-x86_64-pc-windows-msvc.zip"
	for _, tag := range []string{"v2.5.0", "nightly", "canary-2026", "v2.5.0-rc.1", "latest", "v9999999999.0.0"} {
		t.Log("deno tag", tag, "accepted:", len(selectToolReleases("deno", []toolProviderRelease{mk(tag, "deno-x86_64-pc-windows-msvc.zip", u)})) == 1, "stableToolTag:", stableToolTag("deno", tag))
	}
	y := "https://github.com/yt-dlp/yt-dlp/releases/download/x/yt-dlp.exe"
	for _, tag := range []string{"2026.11.23", "nightly", "2026.11.23.123456", "master"} {
		t.Log("yt-dlp tag", tag, "accepted:", len(selectToolReleases("yt-dlp", []toolProviderRelease{mk(tag, "yt-dlp.exe", y)})) == 1, "stableToolTag:", stableToolTag("yt-dlp", tag))
	}
	for _, bad := range []string{"HTTPS://github.com/yt-dlp/yt-dlp/releases/download/x/yt-dlp.exe", "https://github.com:443/yt-dlp/yt-dlp/releases/download/x/yt-dlp.exe", "https://github.com./yt-dlp/yt-dlp/releases/download/x/yt-dlp.exe", "https://user@github.com/yt-dlp/yt-dlp/releases/download/x/yt-dlp.exe", "https://github.com/yt-dlp/yt-dlp/releases/download/x/../../../../evil/x/yt-dlp.exe", "https://github.com/yt-dlp/yt-dlp-evil/releases/download/x/yt-dlp.exe", "https://github.com/yt-dlp/yt-dlp/releases/download/x/yt-dlp.exe?x=1", "https://github.com/yt-dlp/yt-dlp/releases/download/x/yt-dlp.exe#f", "https://github.com/yt-dlp/yt-dlp/releases/download/%2e%2e/x/yt-dlp.exe", "https://github.com/yt-dlp/yt-dlp/releases/download/x\\..\\yt-dlp.exe"} {
		t.Log("url", bad, "trusted:", trustedToolAssetURL(bad, "yt-dlp/yt-dlp"))
	}
	big := mk("2026.11.23", "yt-dlp.exe", y)
	big.Assets[0].Size = 1 << 50
	t.Log("1 PiB asset size accepted:", len(selectToolReleases("yt-dlp", []toolProviderRelease{big})) == 1)
	up := mk("2026.11.23", "yt-dlp.exe", y)
	up.Assets[0].Digest = "sha256:" + strings.Repeat("A", 64)
	t.Log("uppercase digest accepted (hash returned):", selectToolReleases("yt-dlp", []toolProviderRelease{up}))
	two := mk("2026.11.23", "yt-dlp.exe", y)
	two.Assets = append(two.Assets, toolReleaseAsset{Name: "yt-dlp.exe", URL: "https://github.com/yt-dlp/yt-dlp/releases/download/x/yt-dlp.exe", Digest: "sha256:" + strings.Repeat("b", 64), Size: 5})
	t.Log("two same-name assets, picks:", selectToolReleases("yt-dlp", []toolProviderRelease{two})[0].SHA256[:2])
}
