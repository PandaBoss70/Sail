package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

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

// noLinkVolume makes hard links and RENAME_EXCL fail as they do on exFAT and FAT under macOS.
func noLinkVolume(t *testing.T) {
	darwinLinkat = func(int, string, int, string, int) error { return unix.ENOTSUP }
	darwinRenameatx = func(int, string, int, string, uint32) error { return unix.ENOTSUP }
	t.Cleanup(func() { darwinLinkat, darwinRenameatx = unix.Linkat, unix.RenameatxNp })
}

func TestDarwinPublishCopiesWithoutLinksOrExclRename(t *testing.T) {
	noLinkVolume(t)
	dir := t.TempDir()
	f := darwinStage(t, dir, "abc")
	stage := filepath.Join(dir, "stage.part")
	when := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	if e := setOpenFileServerDate(f, when); e != nil {
		t.Fatal(e)
	}
	final := filepath.Join(dir, "out.bin")
	if e := linkStageNoReplace(f, final); e != nil {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(final); e != nil || string(b) != "abc" {
		t.Fatalf("published %q, %v", b, e)
	}
	fi, _ := os.Stat(final)
	if !fi.ModTime().Equal(when) {
		t.Fatalf("copy lost the modification time: %v", fi.ModTime())
	}
	if b, _ := os.ReadFile(stage); string(b) != "abc" {
		t.Fatalf("stage not kept as with a link: %q", b)
	}
}

func TestDarwinPublishCopyNeverOverwrites(t *testing.T) {
	noLinkVolume(t)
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
	victim := filepath.Join(dir, "victim")
	os.WriteFile(victim, []byte("victim"), 0600)
	link := filepath.Join(dir, "link.bin")
	os.Symlink(victim, link)
	if e := linkStageNoReplace(f, link); e == nil {
		t.Fatal("published through a symlink")
	}
	if b, _ := os.ReadFile(victim); string(b) != "victim" {
		t.Fatalf("symlink target changed: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "stage.part")); string(b) != "abc" {
		t.Fatalf("stage lost: %q", b)
	}
}

func TestDarwinInstallDateStageByPathCopiesWithoutLinks(t *testing.T) {
	noLinkVolume(t)
	dir := t.TempDir()
	stage := filepath.Join(dir, ".sail-x.publishing")
	os.WriteFile(stage, []byte("bytes"), 0600)
	final := filepath.Join(dir, "out.bin")
	if e := installDateStage(nil, stage, final); e != nil {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(final); string(b) != "bytes" {
		t.Fatalf("published %q", b)
	}
	os.WriteFile(stage+"2", []byte("other"), 0600)
	if e := installDateStage(nil, stage+"2", final); !errors.Is(e, fs.ErrExist) {
		t.Fatalf("want ErrExist, got %v", e)
	}
	if b, _ := os.ReadFile(final); string(b) != "bytes" {
		t.Fatalf("existing file changed: %q", b)
	}
}

func TestDarwinInstallDateStageByHandleKeepsServerDateWithoutLinks(t *testing.T) {
	noLinkVolume(t)
	dir := t.TempDir()
	stage := filepath.Join(dir, ".sail-x.publishing")
	os.WriteFile(stage, []byte("bytes"), 0600)
	f, e := openServerDateStage(stage)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	when := time.Date(1999, 12, 31, 23, 59, 58, 0, time.UTC)
	if e = setOpenFileServerDate(f, when); e != nil {
		t.Fatal(e)
	}
	final := filepath.Join(dir, "out.bin")
	if e = installDateStage(f, stage, final); e != nil {
		t.Fatal(e)
	}
	fi, e := os.Stat(final)
	if e != nil || !fi.ModTime().Equal(when) {
		t.Fatalf("server date not kept: %v %v", fi, e)
	}
}

func TestDarwinDynamicInstallCopiesWithoutLinks(t *testing.T) {
	noLinkVolume(t)
	dir := t.TempDir()
	source, target := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	os.WriteFile(source, []byte("dyn"), 0600)
	if e := installDynamicNoReplace(source, target); e != nil {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(target); string(b) != "dyn" {
		t.Fatalf("published %q", b)
	}
	os.Remove(source) // a new file, not a write through a link the first install may have made
	os.WriteFile(source, []byte("new"), 0600)
	if e := installDynamicNoReplace(source, target); e == nil {
		t.Fatal("replaced an existing target")
	}
	if b, _ := os.ReadFile(target); string(b) != "dyn" {
		t.Fatalf("existing file changed: %q", b)
	}
}

func TestDarwinSyncCandidateCommitCopiesWithoutExclRename(t *testing.T) {
	noLinkVolume(t)
	dir := t.TempDir()
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	os.WriteFile(filepath.Join(dir, "temp"), []byte("copy"), 0600)
	if e = commitSyncCandidateCopy(root, "temp", "name"); e != nil {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "name")); string(b) != "copy" {
		t.Fatalf("committed %q", b)
	}
	if _, e = os.Lstat(filepath.Join(dir, "temp")); !os.IsNotExist(e) {
		t.Fatalf("source kept after a move: %v", e)
	}
	os.WriteFile(filepath.Join(dir, "temp"), []byte("again"), 0600)
	if e = commitSyncCandidateCopy(root, "temp", "name"); !errors.Is(e, fs.ErrExist) {
		t.Fatalf("want ErrExist, got %v", e)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "name")); string(b) != "copy" {
		t.Fatalf("existing file changed: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "temp")); string(b) != "again" {
		t.Fatalf("source lost: %q", b)
	}
}

// swapAtPath moves the file at p away and puts a decoy there, as another process renaming inside the stage folder would.
func swapAtPath(t *testing.T, p string) {
	if e := os.Rename(p, p+".moved"); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte("decoy"), 0600); e != nil {
		t.Fatal(e)
	}
}

func TestDarwinLinkStageRemovesNameWhenLinkedInodeDiffers(t *testing.T) {
	darwinLinkat = func(fromfd int, from string, tofd int, to string, flags int) error {
		swapAtPath(t, from)
		return unix.Linkat(fromfd, from, tofd, to, flags)
	}
	t.Cleanup(func() { darwinLinkat = unix.Linkat })
	dir := t.TempDir()
	f := darwinStage(t, dir, "abc")
	final := filepath.Join(dir, "out.bin")
	if e := linkStageNoReplace(f, final); e == nil {
		t.Fatal("published a swapped-in file")
	}
	if _, e := os.Lstat(final); !os.IsNotExist(e) {
		t.Fatalf("final name left behind: %v", e)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "stage.part")); string(b) != "decoy" {
		t.Fatalf("decoy touched: %q", b)
	}
}

func TestDarwinLinkStageFallbackRefusesSwappedPath(t *testing.T) {
	darwinLinkat = func(fromfd int, from string, tofd int, to string, flags int) error {
		swapAtPath(t, from)
		return unix.ENOTSUP
	}
	t.Cleanup(func() { darwinLinkat = unix.Linkat })
	dir := t.TempDir()
	f := darwinStage(t, dir, "abc")
	final := filepath.Join(dir, "out.bin")
	if e := linkStageNoReplace(f, final); e == nil {
		t.Fatal("renamed a swapped-in file")
	}
	if _, e := os.Lstat(final); !os.IsNotExist(e) {
		t.Fatalf("final name created: %v", e)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "stage.part")); string(b) != "decoy" {
		t.Fatalf("decoy moved: %q", b)
	}
}
