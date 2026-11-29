package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestDynamicStorageInventoryRetainsAndAccountsEvidence(t *testing.T) {
	path, final, _ := publicationFixture(t)
	value, e := publishPersistentDynamic(context.Background(), path, final)
	if e != nil {
		t.Fatal(e)
	}
	unknown := filepath.Join(value.Directory, "unknown")
	os.WriteFile(unknown, []byte("retained"), 0600)
	inventory, e := inspectPersistentDynamicStorage(context.Background(), path)
	if e != nil {
		t.Fatal(e)
	}
	if inventory.Incomplete || inventory.Files < 4 || inventory.ObservedBytes < value.Publication.Size*2 {
		t.Fatal(inventory)
	}
	found := false
	for _, entry := range inventory.Entries {
		if entry.Path == unknown {
			found = entry.Bytes == 8
		}
	}
	if !found {
		t.Fatal("unknown evidence not accounted")
	}
	got, _ := os.ReadFile(unknown)
	if string(got) != "retained" {
		t.Fatal("inventory mutated unknown file")
	}
}

func TestDynamicInventoryUnknownOutputStageIsNotOwned(t *testing.T) {
	path, final, _ := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(path)
	value.PlannedFinal = final
	saveDynamicWorkspaceManifest(path, value)
	os.MkdirAll(filepath.Dir(final), 0700)
	unknown := filepath.Join(filepath.Dir(final), ".sail-dynamic-publishing-unknown")
	os.WriteFile(unknown, []byte("keep"), 0600)
	inventory, e := inspectPersistentDynamicStorage(context.Background(), path)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, entry := range inventory.Entries {
		if entry.Path == unknown {
			found = entry.Kind == "unowned-stage-candidate-not-deletable"
		}
	}
	if !found {
		t.Fatal("candidate not surfaced")
	}
	got, _ := os.ReadFile(unknown)
	if string(got) != "keep" {
		t.Fatal("candidate changed")
	}
}

func TestDynamicInventoryFindsCandidatesBesideHistoricalOutputs(t *testing.T) {
	path, final, _ := publicationFixture(t)
	value, e := readDynamicWorkspaceManifest(path)
	if e != nil {
		t.Fatal(e)
	}
	value.PlannedFinal = final
	old := filepath.Join(t.TempDir(), "old.bin")
	value.RetainedPublications = []dynamicRetainedPublication{{Final: old, Staged: filepath.Join(filepath.Dir(old), ".sail-dynamic-publishing-bound")}}
	if e = saveDynamicWorkspaceManifest(path, value); e != nil {
		t.Fatal(e)
	}
	candidate := filepath.Join(filepath.Dir(old), ".sail-dynamic-publishing-unrecorded")
	if e = os.WriteFile(candidate, []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	inventory, e := inspectPersistentDynamicStorage(context.Background(), path)
	if e != nil {
		t.Fatal(e)
	}
	count := 0
	for _, entry := range inventory.Entries {
		if entry.Path == candidate {
			count++
			if entry.Kind != "unowned-stage-candidate-not-deletable" || entry.Bytes != 4 {
				t.Fatal(entry)
			}
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
	got, e := os.ReadFile(candidate)
	if e != nil || string(got) != "keep" {
		t.Fatal(string(got), e)
	}
}

func TestDynamicInventoryCandidateBudgetIsSharedAcrossOutputs(t *testing.T) {
	path, final, _ := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(path)
	value.PlannedFinal = final
	old := filepath.Join(t.TempDir(), "old.bin")
	value.RetainedPublications = []dynamicRetainedPublication{{Final: old, Staged: filepath.Join(filepath.Dir(old), ".sail-dynamic-publishing-bound")}}
	if e := saveDynamicWorkspaceManifest(path, value); e != nil {
		t.Fatal(e)
	}
	os.MkdirAll(filepath.Dir(final), 0700)
	for i := 0; i < 1001; i++ {
		if e := os.WriteFile(filepath.Join(filepath.Dir(final), fmt.Sprintf("ordinary-%04d", i)), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	inventory, e := inspectPersistentDynamicStorage(context.Background(), path)
	if e != nil {
		t.Fatal(e)
	}
	if !inventory.Incomplete {
		t.Fatal("candidate scan reported complete after exhausting shared budget")
	}
}
