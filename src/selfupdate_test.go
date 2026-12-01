package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func relFor(tag, asset string, digest string) sailProviderRelease {
	base := "https://github.com/" + sailRepo + "/releases/download/" + tag + "/"
	return sailProviderRelease{Tag: tag, Page: "https://github.com/" + sailRepo + "/releases/tag/" + tag, Prerelease: true,
		Assets: []toolReleaseAsset{{Name: asset, URL: base + asset, Digest: digest, Size: 1000}, {Name: "SHA256SUMS.txt", URL: base + "SHA256SUMS.txt", Size: 100}}}
}

func TestSelectSailRelease(t *testing.T) {
	d := "sha256:" + strings.Repeat("ab", 32)
	raw := []sailProviderRelease{
		relFor("v0.8.0-beta.6", "Sail-0.8.0-Beta-Build6-Portable.zip", d),
		relFor("v0.8.2-beta.9", "Sail-0.8.2-Beta-Build9-Portable.zip", d),
		relFor("v0.8.0-beta.8", "Sail-0.8.0-Beta-Build8-Portable.zip", "sha256:zz"), // no usable digest
		relFor("nightly", "Sail-x-Portable.zip", d),
	}
	raw[1].Assets[0].URL = "https://evil.example/Sail-0.8.2-Beta-Build9-Portable.zip"
	rel, newer, ok := selectSailReleaseFor(raw, "windows")
	if !ok || rel.Tag != "v0.8.0-beta.6" || newer {
		t.Fatal("untrusted or unverifiable releases must be skipped", rel.Tag, newer, ok)
	}
	raw[1].Assets[0].URL = "https://github.com/" + sailRepo + "/releases/download/v0.8.2-beta.9/Sail-0.8.2-Beta-Build9-Portable.zip"
	rel, newer, ok = selectSailReleaseFor(raw, "windows")
	if !ok || rel.Tag != "v0.8.2-beta.9" || !newer || rel.SumsURL == "" {
		t.Fatal(rel.Tag, newer, ok)
	}
	raw[1].Draft = true
	if rel, _, _ = selectSailReleaseFor(raw, "windows"); rel.Tag != "v0.8.0-beta.6" {
		t.Fatal("draft used")
	}
	// Final release beats betas; a lower build is not newer.
	if !sailPartsNewer(func() [4]int { v, _ := sailTagParts("v0.8.2"); return v }(), currentSailParts()) {
		t.Fatal("final should be newer than a beta build")
	}
	v, _ := sailTagParts("v0.8.0-beta.1")
	if sailPartsNewer(v, currentSailParts()) {
		t.Fatal("older build reported newer")
	}
}

func TestSaveVerifiedUpdate(t *testing.T) {
	data := bytes.Repeat([]byte("sail"), 5000)
	sum := sha256.Sum256(data)
	want := hex.EncodeToString(sum[:])
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok.zip")
	if e := saveVerifiedUpdate(bytes.NewReader(data), ok, int64(len(data)), want, nil); e != nil {
		t.Fatal(e)
	}
	for name, c := range map[string]struct {
		body []byte
		size int64
		sum  string
	}{
		"badsum": {data, int64(len(data)), strings.Repeat("0", 64)},
		"short":  {data[:100], int64(len(data)), want},
		"long":   {append(append([]byte{}, data...), 'x'), int64(len(data)), want},
	} {
		p := filepath.Join(dir, name+".zip")
		if e := saveVerifiedUpdate(bytes.NewReader(c.body), p, c.size, c.sum, nil); e == nil {
			t.Fatal(name, "accepted")
		}
		if _, e := os.Stat(p); e == nil {
			t.Fatal(name, "bad file kept")
		}
	}
	if e := saveVerifiedUpdate(bytes.NewReader(data), ok, int64(len(data)), want, nil); e == nil {
		t.Fatal("existing file overwritten")
	}
}

func TestSumsLineFor(t *testing.T) {
	body := "ABCDEF  other.zip\n" + strings.Repeat("1", 64) + " *Sail-x-Portable.zip\n"
	if sumsLineFor(body, "Sail-x-Portable.zip") != strings.Repeat("1", 64) || sumsLineFor(body, "missing") != "" {
		t.Fatal("sums parsing")
	}
}

func TestUpdateActionsRefuseWithoutFreshCheck(t *testing.T) {
	a := testApp(t)
	w := repairRequest(t, a, "sail-update", map[string]interface{}{"Action": "download", "Tag": "v9.9.9"})
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
}

func TestFirstBetaTagWithoutBuildNumberIsRecognized(t *testing.T) {
	v, ok := sailTagParts("v0.8.1-beta")
	if !ok || v != [4]int{0, 8, 1, 1} {
		t.Fatalf("v0.8.1-beta parsed as %v %v", v, ok)
	}
	old := [4]int{0, 8, 0, 7}
	if !sailPartsNewer(v, old) {
		t.Fatal("0.8.1 Beta must be newer than 0.8.0 Beta build 7")
	}
	if sailPartsNewer(v, [4]int{0, 8, 1, 2}) {
		t.Fatal("0.8.1 Beta must not be newer than 0.8.1 Beta build 2")
	}
	if w, _ := sailTagParts("v0.8.1-beta.2"); !sailPartsNewer(w, v) {
		t.Fatal("build 2 must be newer than the first package")
	}
}

func TestSailAssetPatternDarwin(t *testing.T) {
	d := "sha256:" + strings.Repeat("ab", 32)
	tag := "v0.9.0"
	base := "https://github.com/" + sailRepo + "/releases/download/" + tag + "/"
	r := sailProviderRelease{Tag: tag, Page: "https://github.com/" + sailRepo + "/releases/tag/" + tag, Assets: []toolReleaseAsset{
		{Name: "Sail-0.9.0-Portable.zip", URL: base + "Sail-0.9.0-Portable.zip", Digest: d, Size: 1000},
		{Name: "Sail-0.9.0-mac.dmg", URL: base + "Sail-0.9.0-mac.dmg", Digest: d, Size: 1000},
	}}
	rel, _, ok := selectSailReleaseFor([]sailProviderRelease{r}, "darwin")
	if !ok || rel.Asset != "Sail-0.9.0-mac.dmg" {
		t.Fatal(rel.Asset, ok)
	}
	rel, _, ok = selectSailReleaseFor([]sailProviderRelease{r}, "windows")
	if !ok || rel.Asset != "Sail-0.9.0-Portable.zip" {
		t.Fatal(rel.Asset, ok)
	}
	if sailAssetPatternFor("darwin").MatchString("Sail-0.9.0-Portable.zip") || sailAssetPatternFor("windows").MatchString("Sail-0.9.0-mac.dmg") {
		t.Fatal("patterns must not cross")
	}
}
