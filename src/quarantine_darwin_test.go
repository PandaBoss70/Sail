//go:build darwin

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// assertQuarantined checks that path carries com.apple.quarantine in the "0081;<hex seconds>;Sail;" form, written now.
func assertQuarantined(t *testing.T, path string) {
	t.Helper()
	buf := make([]byte, 256)
	n, e := unix.Getxattr(path, quarantineAttr, buf)
	if e != nil {
		t.Fatalf("%s has no %s: %v", path, quarantineAttr, e)
	}
	parts := strings.Split(string(buf[:n]), ";")
	if len(parts) != 4 || parts[0] != "0081" || parts[2] != "Sail" || parts[3] != "" {
		t.Fatalf("unexpected quarantine value %q", buf[:n])
	}
	if parts[1] != strings.ToLower(parts[1]) {
		t.Fatalf("time must be lower-case hex: %q", parts[1])
	}
	sec, e := strconv.ParseInt(parts[1], 16, 64)
	if e != nil || time.Since(time.Unix(sec, 0)).Abs() > time.Minute {
		t.Fatalf("time field %q is not now (%v)", parts[1], e)
	}
}

func TestDarwinQuarantineValueFormat(t *testing.T) {
	if got := quarantineValue(time.Unix(0x6b0f4bdc, 0)); got != "0081;6b0f4bdc;Sail;" {
		t.Fatal(got)
	}
}

func TestDarwinPublishedFileIsQuarantined(t *testing.T) {
	dir := t.TempDir()
	f := darwinStage(t, dir, "abc")
	final := filepath.Join(dir, "out.command")
	if e := linkStageNoReplace(f, final); e != nil {
		t.Fatal(e)
	}
	assertQuarantined(t, final)
}

func TestDarwinRenamePublishIsQuarantined(t *testing.T) {
	darwinLinkat = func(int, string, int, string, int) error { return unix.ENOTSUP }
	t.Cleanup(func() { darwinLinkat = unix.Linkat })
	dir := t.TempDir()
	f := darwinStage(t, dir, "abc")
	final := filepath.Join(dir, "out.command")
	if e := linkStageNoReplace(f, final); e != nil {
		t.Fatal(e)
	}
	assertQuarantined(t, final)
}

func TestDarwinCopyPublishIsQuarantined(t *testing.T) {
	noLinkVolume(t)
	dir := t.TempDir()
	f := darwinStage(t, dir, "abc")
	final := filepath.Join(dir, "out.command")
	if e := linkStageNoReplace(f, final); e != nil {
		t.Fatal(e)
	}
	assertQuarantined(t, final)
}

func TestDarwinLinkPathPublishIsQuarantined(t *testing.T) {
	dir := t.TempDir()
	stage := filepath.Join(dir, "stage.part")
	os.WriteFile(stage, []byte("abc"), 0600)
	final := filepath.Join(dir, "out.command")
	if e := linkPathNoReplace(stage, final); e != nil {
		t.Fatal(e)
	}
	assertQuarantined(t, final)
}

func TestDarwinSyncCandidateCommitIsQuarantined(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "cand.part"), []byte("abc"), 0600)
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	if e := commitSyncCandidateCopy(root, "cand.part", "out.command"); e != nil {
		t.Fatal(e)
	}
	assertQuarantined(t, filepath.Join(dir, "out.command"))
}

func TestDarwinQuarantineFailureDoesNotFailPublish(t *testing.T) {
	darwinFsetxattr = func(int, string, []byte, int) error { return unix.ENOTSUP }
	t.Cleanup(func() { darwinFsetxattr = unix.Fsetxattr })
	dir := t.TempDir()
	f := darwinStage(t, dir, "abc")
	final := filepath.Join(dir, "out.bin")
	if e := linkStageNoReplace(f, final); e != nil {
		t.Fatalf("a quarantine failure must not fail the publish: %v", e)
	}
	if b, _ := os.ReadFile(final); string(b) != "abc" {
		t.Fatalf("published %q", b)
	}
}

// EOPNOTSUPP is a different value from ENOTSUP on darwin; both mean "no hard links here" and must fall back.
func TestDarwinLinkStageFallsBackOnEOPNOTSUPP(t *testing.T) {
	darwinLinkat = func(int, string, int, string, int) error { return unix.EOPNOTSUPP }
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
		t.Fatalf("the rename fallback did not run: %v", e)
	}
}
