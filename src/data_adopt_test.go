package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAdoptInstalledDataPreservesKeysAndCache(t *testing.T) {
	installed := t.TempDir()
	fresh := t.TempDir()
	for name, body := range map[string]string{
		"state.json": `{"language":"en"}`, "torrents.json": `[{"name":"x"}]`,
		"meta-keys.dat": "sealed-meta", "subtitle-keys.dat": "sealed-sub",
		"adult-lock.dat": "lock", "meta-cache/a.json": `{}`, "subtitles/a.srt": "1",
	} {
		p := filepath.Join(installed, name)
		os.MkdirAll(filepath.Dir(p), 0755)
		if e := os.WriteFile(p, []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
	}
	// Fresh copy already ran once: state exists, keys do not.
	os.WriteFile(filepath.Join(fresh, "state.json"), []byte(`{}`), 0600)
	if n := adoptInstalledData(fresh, []string{installed}); n == 0 {
		t.Fatal("nothing adopted")
	}
	for _, name := range []string{"meta-keys.dat", "subtitle-keys.dat", "adult-lock.dat", "torrents.json", "meta-cache/a.json", "subtitles/a.srt"} {
		if _, e := os.Stat(filepath.Join(fresh, name)); e != nil {
			t.Errorf("%s not adopted: %v", name, e)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(fresh, "state.json")); string(b) != `{}` {
		t.Errorf("existing state overwritten: %s", b)
	}
	// Second run: keys present, no-op.
	if n := adoptInstalledData(fresh, []string{installed}); n != 0 {
		t.Errorf("second adoption copied %d, want 0", n)
	}
	// Same folder candidate is ignored.
	empty := t.TempDir()
	if n := adoptInstalledData(empty, []string{empty}); n != 0 {
		t.Errorf("self adoption copied %d", n)
	}
}
