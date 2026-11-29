package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDynamicWorkspaceExclusiveAndNoStaleTakeover(t *testing.T) {
	dir := t.TempDir()
	release, e := ownDynamicWorkspace(dir)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = ownDynamicWorkspace(dir); e == nil {
		t.Fatal("second owner")
	}
	if e = release(); e != nil {
		t.Fatal(e)
	}
	os.Mkdir(filepath.Join(dir, ".sail-dynamic-locked"), 0700)
	if _, e = ownDynamicWorkspace(dir); e == nil {
		t.Fatal("stale lock stolen")
	}
}

func TestDynamicWorkspaceReleaseRefusesChangedOwner(t *testing.T) {
	dir := t.TempDir()
	release, e := ownDynamicWorkspace(dir)
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, ".sail-dynamic-locked", "owner.json")
	if e = os.WriteFile(path, []byte(`{"Token":"different","PID":1}`), 0600); e != nil {
		t.Fatal(e)
	}
	if release() == nil {
		t.Fatal("changed owner removed")
	}
	if _, e = os.Stat(path); e != nil {
		t.Fatal("other owner data deleted")
	}
}
func TestDynamicAssemblyRefusesConcurrentWorkspaceOwner(t *testing.T) {
	dir := t.TempDir()
	release, e := ownDynamicWorkspace(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	if assembleDynamicTransfer(context.Background(), dir, filepath.Join(dir, "output"), layout) == nil {
		t.Fatal("assembly bypassed live workspace owner")
	}
}

func TestConfirmedSchedulerSurfacesWorkspaceReleaseFailure(t *testing.T) {
	dir := t.TempDir()
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	checkpoint := DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		os.WriteFile(filepath.Join(dir, ".sail-dynamic-locked", "owner.json"), []byte(`{"Token":"changed"}`), 0600)
		w.WriteHeader(403)
	}))
	defer server.Close()
	_, e := runConfirmedDynamic(context.Background(), confirmedDynamicConfig{Checkpoint: checkpoint, Workers: 1, MinimumSplit: 100, Directory: dir, Client: server.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	}, Commit: func(DynamicSealedLayout) error { return nil }})
	if e == nil || !strings.Contains(e.Error(), "ownership changed") || !strings.Contains(e.Error(), "403") {
		t.Fatal(e)
	}
}

func TestDynamicExplicitRecoveryRefusesLiveAndRetainsAbandonedMetadata(t *testing.T) {
	dir := t.TempDir()
	release, e := ownDynamicWorkspace(dir)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = recoverAbandonedDynamicWorkspace(dir); e == nil {
		t.Fatal("live owner stolen")
	}
	if e = release(); e != nil {
		t.Fatal(e)
	}
	lock := filepath.Join(dir, ".sail-dynamic-locked")
	os.Mkdir(lock, 0700)
	os.WriteFile(filepath.Join(lock, "unknown"), []byte("retained"), 0600)
	release, e = recoverAbandonedDynamicWorkspace(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	matches, _ := filepath.Glob(filepath.Join(dir, ".sail-dynamic-abandoned-*", "unknown"))
	if len(matches) != 1 {
		t.Fatal(matches)
	}
	got, _ := os.ReadFile(matches[0])
	if string(got) != "retained" {
		t.Fatal("evidence changed")
	}
}

func TestDynamicKernelGuardCrashHelper(t *testing.T) {
	dir := os.Getenv("SAIL_DYNAMIC_GUARD_HELPER")
	if dir == "" {
		return
	}
	release, e := ownDynamicWorkspace(dir)
	if e != nil {
		os.Exit(4)
	}
	defer release()
	if e = os.WriteFile(filepath.Join(dir, "ready"), nil, 0600); e != nil {
		os.Exit(5)
	}
	select {}
}

func TestDynamicKernelGuardReleasedOnProcessDeath(t *testing.T) {
	dir := t.TempDir()
	command := exec.Command(os.Args[0], "-test.run=^TestDynamicKernelGuardCrashHelper$")
	command.Env = append(os.Environ(), "SAIL_DYNAMIC_GUARD_HELPER="+dir)
	if e := command.Start(); e != nil {
		t.Fatal(e)
	}
	defer command.Process.Kill()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, e := os.Stat(filepath.Join(dir, "ready")); e == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not own workspace")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, e := recoverAbandonedDynamicWorkspace(dir); e == nil {
		t.Fatal("live child ownership stolen")
	}
	if e := command.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	command.Wait()
	if _, e := ownDynamicWorkspace(dir); e == nil {
		t.Fatal("implicit recovery allowed")
	}
	release, e := recoverAbandonedDynamicWorkspace(dir)
	if e != nil {
		t.Fatal(e)
	}
	if e = release(); e != nil {
		t.Fatal(e)
	}
}

func TestPersistentDynamicOwnershipRecoveryAllBoundFolders(t *testing.T) {
	path, _, _ := publicationFixture(t)
	value, e := readDynamicWorkspaceManifest(path)
	if e != nil {
		t.Fatal(e)
	}
	value.Recovery = &dynamicRecoveryIntent{Source: value.Directory, Destination: filepath.Join(t.TempDir(), "pending")}
	if e = saveDynamicWorkspaceManifest(path, value); e != nil {
		t.Fatal(e)
	}
	for _, dir := range []string{filepath.Dir(path), value.Directory, value.Recovery.Destination} {
		if e = os.MkdirAll(filepath.Join(dir, ".sail-dynamic-locked"), 0700); e != nil {
			t.Fatal(e)
		}
	}
	if e = recoverPersistentDynamicOwnership(path); e != nil {
		t.Fatal(e)
	}
	for _, dir := range []string{filepath.Dir(path), value.Directory, value.Recovery.Destination} {
		release, e := ownDynamicWorkspace(dir)
		if e != nil {
			t.Fatal(e)
		}
		release()
		records, _ := filepath.Glob(filepath.Join(dir, ".sail-dynamic-abandoned-*"))
		if len(records) != 1 {
			t.Fatal(records)
		}
	}
}

func TestDynamicOwnershipCapOnlyWhenRetainingAnotherRecord(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 64; i++ {
		if e := os.Mkdir(filepath.Join(dir, fmt.Sprintf(".sail-dynamic-abandoned-%02d", i)), 0700); e != nil {
			t.Fatal(e)
		}
	}
	release, e := recoverAbandonedDynamicWorkspace(dir)
	if e != nil {
		t.Fatal("no stale metadata should not consume another slot", e)
	}
	if e = release(); e != nil {
		t.Fatal(e)
	}
	lock := filepath.Join(dir, ".sail-dynamic-locked")
	if e = os.Mkdir(lock, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e = recoverAbandonedDynamicWorkspace(dir); e == nil {
		t.Fatal("retention cap bypassed")
	}
	if _, e = os.Stat(lock); e != nil {
		t.Fatal("stale metadata changed", e)
	}
}
