//go:build linux

package main

import (
	"context"
	"golang.org/x/sys/unix"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A subprocess-only file-size limit produces a real storage write failure
// without filling the host disk or imposing a limit on the parent test runner.
func TestDynamicAssemblyStorageFailureChild(t *testing.T) {
	if os.Getenv("SAIL_DYNAMIC_STORAGE_CHILD") == "" {
		return
	}
	path, final, _ := publicationFixture(t)
	before, e := readDynamicWorkspaceManifest(path)
	if e != nil {
		t.Fatal(e)
	}
	var limit unix.Rlimit
	if e = unix.Getrlimit(unix.RLIMIT_FSIZE, &limit); e != nil {
		t.Fatal(e)
	}
	limit.Cur = 1024
	if e = unix.Setrlimit(unix.RLIMIT_FSIZE, &limit); e != nil {
		t.Fatal(e)
	}
	if _, e = publishPersistentDynamic(context.Background(), path, final); e == nil {
		t.Fatal("storage write failure not reported")
	}
	after, e := readDynamicWorkspaceManifest(path)
	if e != nil {
		t.Fatal(e)
	}
	if after.Publication != nil || settingsToken(before.Checkpoint) != settingsToken(after.Checkpoint) {
		t.Fatal("failed assembly committed")
	}
	if _, e = os.Lstat(final); !os.IsNotExist(e) {
		t.Fatal("failed final exists", e)
	}
	if e = verifyDynamicSeals(context.Background(), before.Directory, before.Checkpoint); e != nil {
		t.Fatal("parts changed", e)
	}
	stages, _ := filepath.Glob(filepath.Join(filepath.Dir(final), ".sail-dynamic-publishing-*"))
	if len(stages) != 0 {
		t.Fatal("failed assembly stage remains", stages)
	}
}
func TestDynamicAssemblyStorageFailureRetainsConfirmedParts(t *testing.T) {
	command := exec.Command(os.Args[0], "-test.run=^TestDynamicAssemblyStorageFailureChild$")
	command.Env = append(os.Environ(), "SAIL_DYNAMIC_STORAGE_CHILD=1")
	out, e := command.CombinedOutput()
	if e != nil {
		t.Fatal(e, string(out))
	}
}
