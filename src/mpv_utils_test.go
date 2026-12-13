package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// mp.utils is a module: without requiring it every JSON read in the skin returned nothing, which is what left the
// subtitle panel with no language rows and the arrows with no neighbours.
func TestSkinLoadsMpUtilsBeforeReadingFiles(t *testing.T) {
	if !strings.Contains(mpvSkinLua, "require 'mp.utils'") {
		t.Fatal("the skin never loads mp.utils")
	}
	if strings.Contains(mpvSkinLua, "return parsejson(raw)") {
		t.Fatal("parsejson still calls itself")
	}
	if strings.Contains(mpvSkinLua, "mp.utils.read_file") {
		t.Fatal("the skin still gates a read on mp.utils being loaded already")
	}
	if !strings.Contains(mpvLuaScript, "require 'mp.utils'") {
		t.Fatal("the player script never loads mp.utils")
	}
	if strings.Contains(mpvLuaScript, "mp.utils.read_file") {
		t.Fatal("the player script still reads through an unloaded mp.utils")
	}
}

// The languages the user picked travel on the command line, so the panel's rows do not depend on a file.
func TestPlayerArgsCarryTheLanguages(t *testing.T) {
	args := strings.Join(mpvPlayerArgs("u", "T", "in", "sc", "sk", playerExtra{
		SubLangs: []string{"Arabic", "English", "French"},
	}), "\n")
	if !strings.Contains(args, "sail-langs=Arabic|English|French") {
		t.Fatalf("the languages are not on the command line: %s", args)
	}
	if !strings.Contains(mpvSkinLua, `o["sail-langs"]`) {
		t.Fatal("the skin does not read the languages from the command line")
	}
	if !strings.Contains(mpvSkinLua, `for i, lg in ipairs(state.user_langs) do rows[#rows+1] = {name = lg, group = "lang", lang_i = i} end`) {
		t.Fatal("the panel has no row per configured language")
	}
}

type panelFile struct {
	UserLangs    []string     `json:"user_langs"`
	TorrentFiles []mpvSubFile `json:"torrent_files"`
	Online       map[string][]mpvSubOnline
	Note         string `json:"note"`
}

func readPanelOrNil(t *testing.T, dir string) *panelFile {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "sail-subs.json"))
	if err != nil {
		return nil
	}
	var m panelFile
	if err := json.Unmarshal(b, &m); err != nil {
		return nil
	}
	return &m
}

// Before the search answers, the panel says it is searching instead of showing an empty column.
func TestLaunchPanelSaysItIsSearching(t *testing.T) {
	dir := withPlayerDir(t)
	pnOut := filepath.Join(t.TempDir(), "pn.json")
	fakePlayer(t)
	t.Setenv("ZZ_PN_SRC", filepath.Join(dir, "sail-pn.json"))
	t.Setenv("ZZ_PN_OUT", pnOut)
	t.Setenv("ZZ_ARGS_OUT", filepath.Join(t.TempDir(), "args.txt"))
	a, _, h, names := subsPack(t)
	saveSubKeys(a.dir, subKeys{SubDL: "dlkey12345"})
	if err := a.watchTorrent(h, indexOf(names, "Show.S03E02.mkv"), true, "x"); err != nil {
		t.Fatal(err)
	}
	var m *panelFile
	for i := 0; i < 200; i++ {
		if m = readPanelOrNil(t, dir); m != nil && m.Note != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if m == nil {
		t.Fatal("the panel file was never written")
	}
	if m.Note != "searching" {
		t.Fatalf("the panel says %q before the search answers", m.Note)
	}
	if strings.Join(m.UserLangs, ",") != "Arabic" {
		t.Fatalf("the panel's language rows: %v", m.UserLangs)
	}
	if len(m.TorrentFiles) != 1 || filepath.Base(m.TorrentFiles[0].Name) != "Show.S03E02.ar.srt" {
		t.Fatalf("the panel's own files: %+v", m.TorrentFiles)
	}
}
