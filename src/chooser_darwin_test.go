//go:build darwin

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func stubOsascript(t *testing.T, f func(args ...string) ([]byte, error)) {
	old := runOsascript
	runOsascript = f
	t.Cleanup(func() { runOsascript = old })
}

func TestChooseFolderPassesInitialAsArgument(t *testing.T) {
	initial := `/Users/x/My "odd" folder/مجلد`
	var got []string
	stubOsascript(t, func(args ...string) ([]byte, error) { got = args; return []byte("/Users/x/Out/\n"), nil })
	if _, e := chooseFolder(initial); e != nil {
		t.Fatal(e)
	}
	if len(got) == 0 || got[len(got)-1] != initial {
		t.Fatalf("initial folder must be the last argv item: %q", got)
	}
	for i, a := range got[:len(got)-1] {
		if strings.Contains(a, initial) || strings.Contains(a, "odd") {
			t.Fatalf("initial folder leaked into argv[%d]: %q", i, a)
		}
	}
	if strings.Contains(chooseFolderScript(), "odd") {
		t.Fatal("script text must not carry the folder")
	}
}

func TestChooseFolderCancelReturnsEmpty(t *testing.T) {
	stubOsascript(t, func(args ...string) ([]byte, error) {
		return []byte("execution error: User canceled. (-128)\n"), &exec.ExitError{}
	})
	p, e := chooseFolder("/tmp")
	if p != "" || e != nil {
		t.Fatalf("cancel: %q %v", p, e)
	}
}

func TestChooseFolderScriptSendsNoAppleEventToOtherApps(t *testing.T) {
	s := chooseFolderScript()
	if strings.Contains(s, "tell application") || strings.Contains(s, "System Events") {
		t.Fatalf("the script must not address another app (Automation consent): %s", s)
	}
	if !strings.Contains(s, "\n\tactivate\n") {
		t.Fatal("the script must bring osascript itself to the front")
	}
}

func TestChooseFolderOnlyUserCancelIsCancel(t *testing.T) {
	// An error that merely starts with -128 is a failure, not a cancel.
	stubOsascript(t, func(args ...string) ([]byte, error) {
		return []byte("execution error: Some other failure. (-1280)\n"), &exec.ExitError{}
	})
	if p, e := chooseFolder("/tmp"); p != "" || e == nil {
		t.Fatalf("want an error, got %q %v", p, e)
	}
}

func TestChooseFolderOtherErrorIsReported(t *testing.T) {
	stubOsascript(t, func(args ...string) ([]byte, error) { return []byte("boom"), errors.New("exit 1") })
	if _, e := chooseFolder("/tmp"); e == nil {
		t.Fatal("expected error")
	}
}

func TestChooseFolderTrimsResult(t *testing.T) {
	stubOsascript(t, func(args ...string) ([]byte, error) { return []byte("/Users/x/Downloads/\n"), nil })
	p, e := chooseFolder("")
	if e != nil || p != "/Users/x/Downloads" {
		t.Fatalf("%q %v", p, e)
	}
}

func TestExtensionFolderForUserCopiesBundleCopy(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Contents", "Resources", "Browser-Extension")
	os.MkdirAll(filepath.Join(src, "sub"), 0o755)
	os.WriteFile(filepath.Join(src, "manifest.json"), []byte("new"), 0o644)
	os.WriteFile(filepath.Join(src, "sub", "a.js"), []byte("a"), 0o644)
	os.Symlink("/etc/hosts", filepath.Join(src, "link"))
	data := filepath.Join(root, "data")
	os.MkdirAll(filepath.Join(data, "Browser-Extension"), 0o755)
	os.WriteFile(filepath.Join(data, "Browser-Extension", "stale.txt"), []byte("old"), 0o644)
	got, e := extensionFolderFromBundle(filepath.Join(root, "Contents", "MacOS"), data)
	if e != nil || got != filepath.Join(data, "Browser-Extension") {
		t.Fatal(got, e)
	}
	if b, _ := os.ReadFile(filepath.Join(got, "sub", "a.js")); string(b) != "a" {
		t.Fatal("not copied")
	}
	if _, e := os.Lstat(filepath.Join(got, "stale.txt")); e == nil {
		t.Fatal("stale file kept")
	}
	if _, e := os.Lstat(filepath.Join(got, "link")); e == nil {
		t.Fatal("symlink copied")
	}
	if _, e := extensionFolderFromBundle(filepath.Join(root, "nope"), data); e == nil {
		t.Fatal("missing source must fail")
	}
}
