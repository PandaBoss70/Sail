package main

import (
	"strings"
	"testing"
)

func TestSubStyleDefaults(t *testing.T) {
	j := strings.Join(subStyleArgs(TorrentSettings{}), " ")
	for _, k := range []string{"--sub-font=Arial", "--sub-font-size=36", "--sub-pos=100", "--sub-color=#FFFFFFFF", "--sub-border-size=3", "--sub-border-color=#FF000000"} {
		if !strings.Contains(j, k) {
			t.Fatalf("defaults lack %q: %s", k, j)
		}
	}
}

func TestSubStyleBoxAndOutlineOff(t *testing.T) {
	j := strings.Join(subStyleArgs(TorrentSettings{SubBox: true, SubBackColor: "#112233", SubBackOpacity: 50, SubTextColor: "#ffee00", SubTextOpacity: 80, SubRaise: 10, SubFont: "Tahoma", SubSize: 60}), " ")
	for _, k := range []string{"--sub-border-style=background-box", "--sub-back-color=#7F112233", "--sub-color=#CCFFEE00", "--sub-pos=90", "--sub-font=Tahoma", "--sub-font-size=60"} {
		if !strings.Contains(j, k) {
			t.Fatalf("box lacks %q: %s", k, j)
		}
	}
	j = strings.Join(subStyleArgs(TorrentSettings{NoSubOutline: true}), " ")
	if !strings.Contains(j, "--sub-border-size=0") || strings.Contains(j, "background-box") {
		t.Fatal(j)
	}
}

func TestSubStyleRejectsBadValues(t *testing.T) {
	s := TorrentSettings{SubFont: "Evil,Font\"", SubTextColor: "red; rm", SubSize: 9999, SubRaise: 500, SubOutlineWidth: -3, SubBackOpacity: 1000}.clean()
	if s.SubFont != "" || s.SubTextColor != "#FFFFFF" || s.SubSize != 100 || s.SubRaise != 60 || s.SubOutlineWidth != 1 || s.SubBackOpacity != 100 {
		t.Fatalf("%+v", s)
	}
	if v := (TorrentSettings{SubLang: "zz"}).clean().SubLang; v != "" {
		t.Fatal("unknown language kept")
	}
}

func TestFontNamesFromRegistry(t *testing.T) {
	got := fontNamesFromRegistryValueNames([]string{"Arial (TrueType)", "Cambria & Cambria Math (TrueType)", "Segoe UI Bold (TrueType)", "arial (OpenType)", "Segoe UI (TrueType)"})
	want := "Arial|Cambria|Cambria Math|Segoe UI|Segoe UI Bold"
	if strings.Join(got, "|") != want {
		t.Fatal(got)
	}
	if len(installedFonts()) == 0 {
		t.Fatal("no fonts offered")
	}
}

func TestSubStyleShadow(t *testing.T) {
	j := strings.Join(subStyleArgs(TorrentSettings{SubShadow: true}), " ")
	if !strings.Contains(j, "--sub-shadow-offset=2") || !strings.Contains(j, "--sub-border-size=3") {
		t.Fatal(j)
	}
	j = strings.Join(subStyleArgs(TorrentSettings{SubShadow: true, NoSubOutline: true}), " ")
	if strings.Index(j, "--sub-shadow-offset=0") > strings.Index(j, "--sub-shadow-offset=2") || !strings.Contains(j, "--sub-shadow-offset=2") {
		t.Fatal(j)
	}
	j = strings.Join(subStyleArgs(TorrentSettings{SubShadow: true, SubBox: true}), " ")
	if strings.Contains(j, "shadow") {
		t.Fatal(j)
	}
}
