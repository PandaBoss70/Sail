//go:build darwin

package main

import (
	"os"
	"testing"
)

func TestDarwinInstalledFontsHasArial(t *testing.T) {
	fonts := installedFonts()
	has := map[string]bool{}
	for _, f := range fonts {
		has[f] = true
	}
	if !has["Arial"] {
		t.Fatalf("no Arial in %v", fonts)
	}
	if _, e := os.Stat("/System/Library/Fonts/Helvetica.ttc"); e == nil && !has["Helvetica"] {
		t.Fatalf("Helvetica.ttc is installed but not listed: %v", fonts)
	}
	for _, f := range fonts {
		if f == "" || f[0] == '.' {
			t.Fatalf("hidden or empty name %q", f)
		}
	}
	// No readable fonts: the fallback list, still with Arial.
	got := macFontFamilies([]string{t.TempDir()})
	if len(got) != len(withArial(fallbackFonts)) {
		t.Fatalf("fallback %v", got)
	}
}
