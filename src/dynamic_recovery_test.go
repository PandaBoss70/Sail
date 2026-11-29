package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestDynamicExplicitRecoveryPreservesCrashTail(t *testing.T) {
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	source := t.TempDir()
	path := dynamicPartPath(source, layout.Spans[0].ID)
	os.WriteFile(path, []byte("confirmed"), 0600)
	sealed, e := sealDynamicParts(context.Background(), source, layout)
	if e != nil {
		t.Fatal(e)
	}
	f, _ := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	f.Write([]byte("crash-tail"))
	f.Close()
	parent := t.TempDir()
	destination, e := recoverDynamicConfirmedPrefixes(context.Background(), source, parent, sealed)
	if e != nil {
		t.Fatal(e)
	}
	if e = verifyDynamicSeals(context.Background(), destination, sealed); e != nil {
		t.Fatal(e)
	}
	old, _ := os.ReadFile(path)
	newBytes, _ := os.ReadFile(dynamicPartPath(destination, layout.Spans[0].ID))
	if string(old) != "confirmedcrash-tail" || string(newBytes) != "confirmed" {
		t.Fatal(string(old), string(newBytes))
	}
	os.WriteFile(path, []byte("corruptedcrash-tail"), 0600)
	if _, e = recoverDynamicConfirmedPrefixes(context.Background(), source, parent, sealed); e == nil {
		t.Fatal("corrupt prefix accepted")
	}
	dirs, _ := os.ReadDir(parent)
	if len(dirs) != 1 {
		t.Fatal("failed recovery leaked", dirs)
	}
	if _, e = os.Stat(filepath.Join(destination, filepath.Base(path))); e != nil {
		t.Fatal(e)
	}
}

func TestDynamicRecoveryReusesBoundPartialStage(t *testing.T) {
	for _, bad := range []bool{false, true} {
		t.Run(fmt.Sprint(bad), func(t *testing.T) {
			path, _, payload := publicationFixture(t)
			value, e := readDynamicWorkspaceManifest(path)
			if e != nil {
				t.Fatal(e)
			}
			destination := filepath.Join(t.TempDir(), "destination")
			os.Mkdir(destination, 0700)
			part := value.Checkpoint.Parts[0]
			prefix := append([]byte(nil), payload[:1000]...)
			if bad {
				prefix[1] ^= 1
			}
			stage := filepath.Join(destination, ".sail-copy-"+part.ID)
			os.WriteFile(stage, prefix, 0600)
			e = copyDynamicConfirmedPrefixes(context.Background(), value.Directory, destination, value.Checkpoint)
			if bad {
				if e == nil {
					t.Fatal("bad stage accepted")
				}
				got, _ := os.ReadFile(stage)
				if !bytes.Equal(got, prefix) {
					t.Fatal("bad stage changed")
				}
			} else {
				if e != nil {
					t.Fatal(e)
				}
				if _, e = os.Stat(stage); !os.IsNotExist(e) {
					t.Fatal("stage not installed", e)
				}
				if e = verifyDynamicSeals(context.Background(), destination, value.Checkpoint); e != nil {
					t.Fatal(e)
				}
			}
		})
	}
}

func TestDynamicRecoveryReconcilesExactInstalledStageOnly(t *testing.T) {
	path, _, _ := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(path)
	destination := filepath.Join(t.TempDir(), "destination")
	if e := copyDynamicConfirmedPrefixes(context.Background(), value.Directory, destination, value.Checkpoint); e != nil {
		t.Fatal(e)
	}
	part := value.Checkpoint.Parts[0]
	stage := filepath.Join(destination, ".sail-copy-"+part.ID)
	if e := os.Link(dynamicPartPath(destination, part.ID), stage); e != nil {
		t.Fatal(e)
	}
	if e := copyDynamicConfirmedPrefixes(context.Background(), value.Directory, destination, value.Checkpoint); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(stage); !os.IsNotExist(e) {
		t.Fatal("exact owned stage retained", e)
	}
	os.WriteFile(stage, []byte("foreign"), 0600)
	if e := copyDynamicConfirmedPrefixes(context.Background(), value.Directory, destination, value.Checkpoint); e == nil {
		t.Fatal("conflicting stage accepted")
	}
	got, _ := os.ReadFile(stage)
	if string(got) != "foreign" {
		t.Fatal("conflict changed")
	}
}
