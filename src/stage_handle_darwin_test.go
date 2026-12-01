package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func darwinStage(t *testing.T, dir, content string) *os.File {
	t.Helper()
	f, e := openExclusiveStage(dir, "stage.part")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.Close() })
	if _, e = f.WriteString(content); e != nil {
		t.Fatal(e)
	}
	return f
}

func TestDarwinLinkStageNoReplacePublishes(t *testing.T) {
	dir := t.TempDir()
	f := darwinStage(t, dir, "abc")
	final := filepath.Join(dir, "out.bin")
	if e := linkStageNoReplace(f, final); e != nil {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(final); e != nil || string(b) != "abc" {
		t.Fatalf("published %q, %v", b, e)
	}
}

func TestDarwinLinkStageNoReplaceRefusesExisting(t *testing.T) {
	dir := t.TempDir()
	f := darwinStage(t, dir, "abc")
	final := filepath.Join(dir, "out.bin")
	os.WriteFile(final, []byte("old"), 0600)
	if e := linkStageNoReplace(f, final); !errors.Is(e, fs.ErrExist) {
		t.Fatalf("want ErrExist, got %v", e)
	}
	if b, _ := os.ReadFile(final); string(b) != "old" {
		t.Fatalf("existing file changed: %q", b)
	}
}

func TestDarwinLinkStageNoReplaceRefusesSymlinkTarget(t *testing.T) {
	dir := t.TempDir()
	f := darwinStage(t, dir, "abc")
	victim := filepath.Join(dir, "victim")
	os.WriteFile(victim, []byte("victim"), 0600)
	final := filepath.Join(dir, "out.bin")
	if e := os.Symlink(victim, final); e != nil {
		t.Fatal(e)
	}
	if e := linkStageNoReplace(f, final); e == nil {
		t.Fatal("published over a symlink")
	}
	if b, _ := os.ReadFile(victim); string(b) != "victim" {
		t.Fatalf("symlink target changed: %q", b)
	}
	if fi, e := os.Lstat(final); e != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink at the final name was replaced")
	}
}

func TestDarwinLinkStageFallbackWithoutHardLinks(t *testing.T) {
	darwinLinkat = func(int, string, int, string, int) error { return unix.ENOTSUP }
	t.Cleanup(func() { darwinLinkat = unix.Linkat })
	dir := t.TempDir()
	f := darwinStage(t, dir, "abc")
	final := filepath.Join(dir, "out.bin")
	if e := linkStageNoReplace(f, final); e != nil {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(final); e != nil || string(b) != "abc" {
		t.Fatalf("published %q, %v", b, e)
	}
	if _, e := os.Lstat(filepath.Join(dir, "stage.part")); !os.IsNotExist(e) {
		t.Fatalf("stage name still present after the rename fallback: %v", e)
	}
}

func TestDarwinLinkStageFallbackRefusesExisting(t *testing.T) {
	darwinLinkat = func(int, string, int, string, int) error { return unix.ENOTSUP }
	t.Cleanup(func() { darwinLinkat = unix.Linkat })
	dir := t.TempDir()
	f := darwinStage(t, dir, "abc")
	final := filepath.Join(dir, "out.bin")
	os.WriteFile(final, []byte("old"), 0600)
	if e := linkStageNoReplace(f, final); !errors.Is(e, fs.ErrExist) {
		t.Fatalf("want ErrExist, got %v", e)
	}
	if b, _ := os.ReadFile(final); string(b) != "old" {
		t.Fatalf("existing file changed: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "stage.part")); string(b) != "abc" {
		t.Fatalf("stage lost: %q", b)
	}
}

func TestDarwinReopenReadOnlyIsSameFileAndReadOnly(t *testing.T) {
	f := darwinStage(t, t.TempDir(), "abc")
	ro, e := reopenReadOnly(f)
	if e != nil {
		t.Fatal(e)
	}
	defer ro.Close()
	if _, e = ro.Write([]byte("x")); e == nil {
		t.Fatal("write through the read-only reopen succeeded")
	}
	a, _ := f.Stat()
	b, _ := ro.Stat()
	if !os.SameFile(a, b) {
		t.Fatal("reopen is a different file")
	}
}

func TestDarwinReopenReadOnlyFollowsInodeAfterRename(t *testing.T) {
	dir := t.TempDir()
	f := darwinStage(t, dir, "original")
	stage := filepath.Join(dir, "stage.part")
	if e := os.Rename(stage, filepath.Join(dir, "moved")); e != nil {
		t.Fatal(e)
	}
	os.WriteFile(stage, []byte("replacement"), 0600)
	ro, e := reopenReadOnly(f)
	if e != nil {
		t.Fatal(e)
	}
	defer ro.Close()
	if b, _ := io.ReadAll(ro); string(b) != "original" {
		t.Fatalf("reopened %q, want the original inode", b)
	}
}

func TestDarwinRenameNoReplaceIn(t *testing.T) {
	dir := t.TempDir()
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	os.WriteFile(filepath.Join(dir, "a"), []byte("a"), 0600)
	if e = renameNoReplaceIn(root, dir, "a", "b"); e != nil {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "b")); string(b) != "a" {
		t.Fatalf("renamed content %q", b)
	}
	os.WriteFile(filepath.Join(dir, "a"), []byte("new"), 0600)
	if e = renameNoReplaceIn(root, dir, "a", "b"); !errors.Is(e, fs.ErrExist) {
		t.Fatalf("want ErrExist, got %v", e)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a")); string(b) != "new" {
		t.Fatalf("source changed: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "b")); string(b) != "a" {
		t.Fatalf("target replaced: %q", b)
	}
}

func TestDarwinOpenPartForPublishRefusesSymlinkAndDir(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	os.WriteFile(target, []byte("x"), 0600)
	link := filepath.Join(dir, "link")
	os.Symlink(target, link)
	if f, e := openPartForPublish(link, os.O_RDONLY); e == nil {
		f.Close()
		t.Fatal("opened through a symlink")
	}
	sub := filepath.Join(dir, "sub")
	os.Mkdir(sub, 0700)
	if f, e := openPartForPublish(sub, os.O_RDONLY); e == nil {
		f.Close()
		t.Fatal("opened a directory")
	}
	f, e := openPartForPublish(target, os.O_RDONLY)
	if e != nil {
		t.Fatal(e)
	}
	f.Close()
}
