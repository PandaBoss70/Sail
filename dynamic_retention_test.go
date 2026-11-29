package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDynamicForgetRetainedReferencesNeverDeletesFiles(t *testing.T) {
	manifest, _, _ := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(manifest)
	oldFolder := t.TempDir()
	oldFile := filepath.Join(t.TempDir(), "old.bin")
	stage := filepath.Join(filepath.Dir(oldFile), ".sail-dynamic-publishing-old")
	os.WriteFile(oldFile, []byte("old"), 0600)
	os.WriteFile(stage, []byte("stage"), 0600)
	value.RetainedRecoveryDirectories = []string{oldFolder}
	value.RetainedPublications = []dynamicRetainedPublication{{Final: oldFile, Staged: stage, Reason: "test"}}
	if e := saveDynamicWorkspaceManifest(manifest, value); e != nil {
		t.Fatal(e)
	}
	refs, e := listDynamicRetainedReferences(manifest)
	if e != nil || len(refs) != 2 {
		t.Fatal(e, refs)
	}
	if e = forgetDynamicRetainedReference(manifest, "retained-recovery", value.Directory); e == nil {
		t.Fatal("forgot current data")
	}
	for _, ref := range refs {
		if e = forgetDynamicRetainedReference(manifest, ref.Kind, ref.Path); e != nil {
			t.Fatal(e)
		}
	}
	after, e := readDynamicWorkspaceManifest(manifest)
	if e != nil || len(after.RetainedRecoveryDirectories) != 0 || len(after.RetainedPublications) != 0 {
		t.Fatal(e)
	}
	for _, path := range []string{oldFolder, oldFile, stage, value.Directory} {
		if _, e = os.Stat(path); e != nil {
			t.Fatal("file removed", path, e)
		}
	}
	if e = forgetDynamicRetainedReference(manifest, refs[0].Kind, refs[0].Path); e == nil {
		t.Fatal("stale reference accepted")
	}
}

func TestDynamicForgetAtRetentionCapPreservesCurrentBindings(t *testing.T) {
	manifest, _, _ := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(manifest)
	for i := 0; i < 64; i++ {
		value.RetainedRecoveryDirectories = append(value.RetainedRecoveryDirectories, filepath.Join(t.TempDir(), "retained"))
	}
	value.PlannedFinal = filepath.Join(t.TempDir(), "planned.bin")
	if e := saveDynamicWorkspaceManifest(manifest, value); e != nil {
		t.Fatal(e)
	}
	if e := forgetDynamicRetainedReference(manifest, "retained-recovery", value.RetainedRecoveryDirectories[0]); e != nil {
		t.Fatal(e)
	}
	after, e := readDynamicWorkspaceManifest(manifest)
	if e != nil || len(after.RetainedRecoveryDirectories) != 63 || after.PlannedFinal != value.PlannedFinal || after.Directory != value.Directory {
		t.Fatal("forget changed current plan", e)
	}
}
