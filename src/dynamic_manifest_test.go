package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDynamicPersistentRecoveryIntentResumeAndSwitch(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	os.Mkdir(source, 0700)
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	part := dynamicPartPath(source, layout.Spans[0].ID)
	os.WriteFile(part, []byte("confirmed"), 0600)
	checkpoint, e := sealDynamicParts(context.Background(), source, layout)
	if e != nil {
		t.Fatal(e)
	}
	f, _ := os.OpenFile(part, os.O_APPEND|os.O_WRONLY, 0600)
	f.Write([]byte("crash-tail"))
	f.Close()
	path := filepath.Join(root, "control", "manifest.json")
	destination := filepath.Join(root, "recovery-parent", "recovered")
	value := dynamicWorkspaceManifest{Version: 1, Directory: source, Checkpoint: checkpoint, Recovery: &dynamicRecoveryIntent{Source: source, Destination: destination}}
	if e = saveDynamicWorkspaceManifest(path, value); e != nil {
		t.Fatal(e)
	}
	os.MkdirAll(destination, 0700)
	if e = copyDynamicConfirmedPrefixes(context.Background(), source, destination, checkpoint); e != nil {
		t.Fatal(e)
	}
	info, _ := os.Stat(dynamicPartPath(destination, layout.Spans[0].ID))
	result, e := recoverDynamicWorkspace(context.Background(), path, filepath.Join(root, "recovery-parent"))
	if e != nil {
		t.Fatal(e)
	}
	after, _ := os.Stat(dynamicPartPath(destination, layout.Spans[0].ID))
	if !os.SameFile(info, after) {
		t.Fatal("recopied already verified recovery")
	}
	if result.Directory != destination || result.Recovery != nil {
		t.Fatal(result)
	}
	again, e := recoverDynamicWorkspace(context.Background(), path, filepath.Join(root, "recovery-parent"))
	if e != nil || again.Directory != destination {
		t.Fatal(e, again)
	}
	original, _ := os.ReadFile(part)
	if !bytes.Equal(original, []byte("confirmedcrash-tail")) {
		t.Fatal("source changed")
	}
	persisted, e := readDynamicWorkspaceManifest(path)
	if e != nil || persisted.Directory != destination || persisted.Recovery != nil {
		t.Fatal(e, persisted)
	}
}
func TestDynamicRecoveryCanceledRetainsIntentAndOriginal(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	os.Mkdir(source, 0700)
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	part := dynamicPartPath(source, layout.Spans[0].ID)
	os.WriteFile(part, []byte("confirmed"), 0600)
	checkpoint, _ := sealDynamicParts(context.Background(), source, layout)
	f, _ := os.OpenFile(part, os.O_APPEND|os.O_WRONLY, 0600)
	f.Write([]byte("tail"))
	f.Close()
	path := filepath.Join(root, "control", "manifest.json")
	saveDynamicWorkspaceManifest(path, dynamicWorkspaceManifest{Version: 1, Directory: source, Checkpoint: checkpoint})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := recoverDynamicWorkspace(ctx, path, filepath.Join(root, "recovery-parent")); e == nil {
		t.Fatal("cancel ignored")
	}
	value, e := readDynamicWorkspaceManifest(path)
	if e != nil || value.Directory != source || value.Recovery == nil {
		t.Fatal(e, value)
	}
	result, e := recoverDynamicWorkspace(context.Background(), path, filepath.Join(root, "recovery-parent"))
	if e != nil || result.Recovery != nil {
		t.Fatal(e, result)
	}
}

func TestPersistentRecoveryCopyFailureKeepsIntentAndCanRetry(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	os.Mkdir(source, 0700)
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	part := dynamicPartPath(source, layout.Spans[0].ID)
	os.WriteFile(part, []byte("confirmed"), 0600)
	checkpoint, _ := sealDynamicParts(context.Background(), source, layout)
	f, _ := os.OpenFile(part, os.O_APPEND|os.O_WRONLY, 0600)
	f.Write([]byte("tail"))
	f.Close()
	parent := filepath.Join(root, "blocked-parent")
	os.WriteFile(parent, []byte("block"), 0600)
	path := filepath.Join(root, "control", "manifest.json")
	value := dynamicWorkspaceManifest{Version: 1, Directory: source, Checkpoint: checkpoint, Recovery: &dynamicRecoveryIntent{Source: source, Destination: filepath.Join(parent, "recovered")}}
	if e := saveDynamicWorkspaceManifest(path, value); e != nil {
		t.Fatal(e)
	}
	if _, e := recoverDynamicWorkspace(context.Background(), path, parent); e == nil {
		t.Fatal("copy setup failure ignored")
	}
	saved, e := readDynamicWorkspaceManifest(path)
	if e != nil || saved.Recovery == nil || saved.Directory != source {
		t.Fatal(e, saved)
	}
	destination := saved.Recovery.Destination
	os.Remove(parent)
	os.Mkdir(parent, 0700)
	result, e := recoverDynamicWorkspace(context.Background(), path, parent)
	if e != nil || result.Directory != destination {
		t.Fatal("failed retry did not reuse intent", e, result)
	}
	old, _ := os.ReadFile(part)
	if string(old) != "confirmedtail" {
		t.Fatal("original changed")
	}
}

func TestRecoveryRefusesActiveSourceWithoutManifestMutation(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	os.Mkdir(source, 0700)
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	checkpoint := DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}}}
	path := filepath.Join(root, "control", "manifest.json")
	saveDynamicWorkspaceManifest(path, dynamicWorkspaceManifest{Version: 1, Directory: source, Checkpoint: checkpoint})
	before, _ := os.ReadFile(path)
	release, e := ownDynamicWorkspace(source)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	if _, e = recoverDynamicWorkspace(context.Background(), path, filepath.Join(root, "recovery")); e == nil {
		t.Fatal("active source accepted")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("manifest changed before ownership")
	}
}
func TestPersistentSessionRefusesPendingRecoveryBeforeNetwork(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	os.Mkdir(source, 0700)
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	checkpoint := DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}}}
	path := filepath.Join(root, "control", "manifest.json")
	saveDynamicWorkspaceManifest(path, dynamicWorkspaceManifest{Version: 1, Directory: source, Checkpoint: checkpoint, Recovery: &dynamicRecoveryIntent{Source: source, Destination: filepath.Join(root, "recovery", "dest")}})
	_, e := runPersistentDynamicSession(context.Background(), path, confirmedDynamicConfig{})
	if e == nil {
		t.Fatal("pending recovery bypassed")
	}
}

func TestRecoveryRetargetPreservesFailedDestination(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	os.Mkdir(source, 0700)
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	checkpoint := DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}}}
	failed := filepath.Join(root, "failed")
	os.Mkdir(failed, 0700)
	os.WriteFile(filepath.Join(failed, "kept"), []byte("evidence"), 0600)
	path := filepath.Join(root, "control", "manifest.json")
	saveDynamicWorkspaceManifest(path, dynamicWorkspaceManifest{Version: 1, Directory: source, Checkpoint: checkpoint, Recovery: &dynamicRecoveryIntent{Source: source, Destination: failed}})
	next, e := retargetDynamicRecovery(path, filepath.Join(root, "new-parent"))
	if e != nil || next.Recovery.Destination == failed || len(next.RetainedRecoveryDirectories) != 1 || next.RetainedRecoveryDirectories[0] != failed {
		t.Fatal(e, next)
	}
	b, _ := os.ReadFile(filepath.Join(failed, "kept"))
	if string(b) != "evidence" {
		t.Fatal("retarget deleted evidence")
	}
	if _, e = recoverDynamicWorkspace(context.Background(), path, filepath.Join(root, "new-parent")); e != nil {
		t.Fatal(e)
	}
}

func TestRecoveryRetargetRejectsOldAndRetainedNesting(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	os.Mkdir(source, 0700)
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	checkpoint := DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}}}
	path := filepath.Join(root, "control", "manifest.json")
	old := filepath.Join(root, "old-recovery")
	retained := filepath.Join(root, "retained")
	saveDynamicWorkspaceManifest(path, dynamicWorkspaceManifest{Version: 1, Directory: source, Checkpoint: checkpoint, Recovery: &dynamicRecoveryIntent{Source: source, Destination: old}, RetainedRecoveryDirectories: []string{retained}})
	for _, parent := range []string{old, filepath.Join(old, "nested"), retained, filepath.Join(retained, "nested")} {
		if _, e := retargetDynamicRecovery(path, parent); e == nil {
			t.Fatal("retarget overlap accepted", parent)
		}
	}
}
