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

func TestDarwinInstalledFontsCached(t *testing.T) {
	oldRead, oldList := macFontsRead, macFontsList
	defer func() { macFontsMu.Lock(); macFontsRead, macFontsList = oldRead, oldList; macFontsMu.Unlock() }()
	reads := 0
	macFontsMu.Lock()
	macFontsRead = func() []string { reads++; return []string{"Arial", "Helvetica"} }
	macFontsList = nil
	macFontsMu.Unlock()
	a, b := installedFonts(), installedFonts()
	if reads != 1 || len(a) != 2 || &a[0] != &b[0] {
		t.Fatalf("reads %d, %v %v", reads, a, b)
	}
	macFontsMu.Lock()
	macFontsAt = macFontsAt.Add(-macFontsTTL)
	macFontsMu.Unlock()
	installedFonts()
	if reads != 2 {
		t.Fatalf("not re-read after the TTL: %d", reads)
	}
}
