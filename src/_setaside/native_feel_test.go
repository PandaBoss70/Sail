package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeFeelPageScript(t *testing.T) {
	node, e := exec.LookPath("node")
	if e != nil {
		t.Skip("needs node")
	}
	if out, e := exec.Command(node, "testdata/native_feel_test.js").CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
}

func TestNativeFeelScriptIsServedAndLoaded(t *testing.T) {
	if len(nativeFeelUIJS) == 0 || !strings.Contains(string(nativeFeelUIJS), "__sailNativeFeel") {
		t.Fatal("script not embedded")
	}
	if !strings.Contains(string(page), `<script src="native_feel_ui.js"></script>`) {
		t.Fatal("ui.html does not load the script")
	}
}

func TestNativeMenuUsesExistingPagesAndTranslations(t *testing.T) {
	ids := map[int]bool{}
	locales := map[string]map[string]string{}
	for _, dir := range []string{"locales", "extension/locales"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		if len(files) != 11 {
			t.Fatalf("%s: %d locales", dir, len(files))
		}
		for _, f := range files {
			m := map[string]string{}
			b, _ := os.ReadFile(f)
			if json.Unmarshal(b, &m) != nil {
				t.Fatal(f)
			}
			locales[f] = m
		}
	}
	for _, g := range nativeMenuBar {
		for f, m := range locales {
			if m[g.Key] == "" {
				t.Errorf("%s: menu title %q missing", f, g.Key)
			}
		}
		for _, it := range g.Items {
			if it.Key == "" {
				continue
			}
			if ids[it.ID] {
				t.Errorf("duplicate menu id %d", it.ID)
			}
			ids[it.ID] = true
			for f, m := range locales {
				if filepath.Base(filepath.Dir(f)) == "locales" && m[it.Key] == "" {
					t.Errorf("%s: %q missing", f, it.Key)
				}
			}
			if it.ID == menuExit {
				continue
			}
			s, ok := nativeMenuScript(it.ID)
			if !ok || s == "" {
				t.Errorf("menu id %d has no script", it.ID)
			}
			if tab, ok := nativeMenuTabs[it.ID]; ok && !strings.Contains(string(page), `data-tab="`+tab+`"`) {
				t.Errorf("page %q is not in the page", tab)
			}
		}
	}
	if _, ok := nativeMenuScript(9999); ok {
		t.Fatal("unknown id must do nothing")
	}
	if taskbarProgressFlags("normal") != 2 || taskbarProgressFlags("indeterminate") != 1 || taskbarProgressFlags("x") != 0 {
		t.Fatal("taskbar flags")
	}
}

func TestWindowStateIsRemembered(t *testing.T) {
	dir := t.TempDir()
	if _, ok := loadSavedWindow(dir); ok {
		t.Fatal("nothing saved yet")
	}
	want := savedWindow{X: 100, Y: 50, Width: 1200, Height: 800, Maximized: true}
	if e := storeSavedWindow(dir, want); e != nil {
		t.Fatal(e)
	}
	got, ok := loadSavedWindow(dir)
	if !ok || got != want {
		t.Fatalf("got %v %v", got, ok)
	}
	os.WriteFile(filepath.Join(dir, windowStateFile), []byte("{broken"), 0600)
	if _, ok := loadSavedWindow(dir); ok {
		t.Fatal("a damaged file must be ignored")
	}
	on := func(x, y, w, h int) bool { return x >= 0 && y >= 0 && x < 3000 }
	if !usableSavedWindow(want, 900, 600, on) {
		t.Fatal("good place refused")
	}
	for _, bad := range []savedWindow{{X: 0, Y: 0, Width: 100, Height: 100}, {X: -9000, Y: 0, Width: 1200, Height: 800}, {X: 0, Y: 0, Width: 99999, Height: 800}} {
		if usableSavedWindow(bad, 900, 600, on) {
			t.Fatalf("accepted %v", bad)
		}
	}
	if usableSavedWindow(want, 900, 600, nil) {
		t.Fatal("no screen check means no restore")
	}
}

func TestSetupOptionFlag(t *testing.T) {
	if !setupOptionRequested([]string{"Sail.exe", setupOptionFlag, "startup", "on"}) || setupOptionRequested([]string{"Sail.exe", "startup"}) {
		t.Fatal("flag parsing")
	}
	if runSetupOption("startup", "maybe") != 1 || runSetupOption("nothing", "on") != 1 {
		t.Fatal("bad options must be refused")
	}
}
