package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func publicationFixture(t *testing.T) (string, string, []byte) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "parts")
	os.Mkdir(dir, 0700)
	payload := bytes.Repeat([]byte("exact-dynamic"), 1000)
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 2)
	for _, span := range layout.Spans {
		os.WriteFile(dynamicPartPath(dir, span.ID), payload[span.Start:span.End+1], 0600)
	}
	sealed, e := sealDynamicParts(context.Background(), dir, layout)
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, "control", "manifest.json")
	if e = saveDynamicWorkspaceManifest(path, dynamicWorkspaceManifest{Version: 1, Directory: dir, Checkpoint: sealed}); e != nil {
		t.Fatal(e)
	}
	return path, filepath.Join(root, "final", "payload.bin"), payload
}
func TestPersistentDynamicPublishCleanupIdempotent(t *testing.T) {
	path, final, payload := publicationFixture(t)
	ctx := context.Background()
	value, e := publishPersistentDynamic(ctx, path, final)
	if e != nil {
		t.Fatal(e)
	}
	if value.Publication == nil || !value.Publication.Complete {
		t.Fatal(value)
	}
	got, _ := os.ReadFile(final)
	if !bytes.Equal(got, payload) {
		t.Fatal("wrong final")
	}
	unknown := filepath.Join(value.Directory, "unknown")
	os.WriteFile(unknown, []byte("keep"), 0600)
	if e = cleanupPersistentDynamic(ctx, path); e != nil {
		t.Fatal(e)
	}
	if e = cleanupPersistentDynamic(ctx, path); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(unknown); e != nil {
		t.Fatal(e)
	}
	if _, e = publishPersistentDynamic(ctx, path, final); e != nil {
		t.Fatal(e)
	}
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer server.Close()
	if _, e = runPersistentDynamicSession(ctx, path, confirmedDynamicConfig{Client: server.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	}}); e == nil || hits.Load() != 0 {
		t.Fatal(e, hits.Load())
	}
}
func TestPersistentDynamicPublishCollisionAndBadFinalKeepParts(t *testing.T) {
	path, final, _ := publicationFixture(t)
	os.MkdirAll(filepath.Dir(final), 0700)
	os.WriteFile(final, []byte("original"), 0600)
	if _, e := publishPersistentDynamic(context.Background(), path, final); e == nil {
		t.Fatal("collision overwritten")
	}
	os.Remove(final)
	value, e := publishPersistentDynamic(context.Background(), path, final)
	if e != nil {
		t.Fatal(e)
	}
	os.WriteFile(final, []byte("bad"), 0600)
	if e = cleanupPersistentDynamic(context.Background(), path); e == nil {
		t.Fatal("bad final accepted")
	}
	for _, part := range value.Checkpoint.Parts {
		if _, e = os.Stat(dynamicPartPath(value.Directory, part.ID)); e != nil {
			t.Fatal(e)
		}
	}
}
func TestPersistentDynamicPublishCrashAfterLinkAndPartialCleanup(t *testing.T) {
	path, final, payload := publicationFixture(t)
	value, e := readDynamicWorkspaceManifest(path)
	if e != nil {
		t.Fatal(e)
	}
	os.MkdirAll(filepath.Dir(final), 0700)
	staged := filepath.Join(filepath.Dir(final), ".sail-dynamic-publishing-test")
	os.WriteFile(staged, payload, 0600)
	sum := sha256.Sum256(payload)
	value.Publication = &dynamicPublication{Staged: staged, Final: final, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(payload))}
	if e = saveDynamicWorkspaceManifest(path, value); e != nil {
		t.Fatal(e)
	}
	if e = os.Link(staged, final); e != nil {
		t.Fatal(e)
	}
	value, e = publishPersistentDynamic(context.Background(), path, final)
	if e != nil || !value.Publication.Complete {
		t.Fatal(e)
	}
	os.Remove(dynamicPartPath(value.Directory, value.Checkpoint.Parts[0].ID))
	if e = cleanupPersistentDynamic(context.Background(), path); e != nil {
		t.Fatal(e)
	}
}

func TestDynamicAssemblyChecksContentNotOnlyLength(t *testing.T) {
	path, final, _ := publicationFixture(t)
	value, e := readDynamicWorkspaceManifest(path)
	if e != nil {
		t.Fatal(e)
	}
	part := value.Checkpoint.Parts[0]
	if e = os.WriteFile(dynamicPartPath(value.Directory, part.ID), bytes.Repeat([]byte("z"), int(part.Size)), 0600); e != nil {
		t.Fatal(e)
	}
	os.MkdirAll(filepath.Dir(final), 0700)
	if e = assembleSealedDynamic(context.Background(), value.Directory, final, value.Checkpoint); e == nil {
		t.Fatal("modified content assembled")
	}
	if _, e = os.Stat(final); !os.IsNotExist(e) {
		t.Fatal("bad assembly remains", e)
	}
}

func TestDynamicSpaceRefusesImpossibleRequirement(t *testing.T) {
	if e := ensureDynamicSpace(t.TempDir(), ^uint64(0)); e == nil {
		t.Fatal("impossible space accepted")
	}
}

func TestPersistentDynamicAssemblyIntentResumeAndMismatch(t *testing.T) {
	for _, bad := range []bool{false, true} {
		t.Run(fmt.Sprint(bad), func(t *testing.T) {
			path, final, payload := publicationFixture(t)
			value, _ := readDynamicWorkspaceManifest(path)
			os.MkdirAll(filepath.Dir(final), 0700)
			stage := filepath.Join(filepath.Dir(final), ".sail-dynamic-publishing-resume")
			prefix := append([]byte(nil), payload[:1000]...)
			if bad {
				prefix[0] ^= 1
			}
			os.WriteFile(stage, prefix, 0600)
			value.Assembly = &dynamicAssemblyIntent{Staged: stage, Final: final}
			if e := saveDynamicWorkspaceManifest(path, value); e != nil {
				t.Fatal(e)
			}
			_, e := publishPersistentDynamic(context.Background(), path, final)
			if bad {
				if e == nil {
					t.Fatal("bad prefix accepted")
				}
				got, _ := os.ReadFile(stage)
				if !bytes.Equal(got, prefix) {
					t.Fatal("stage changed")
				}
			} else {
				if e != nil {
					t.Fatal(e)
				}
				got, _ := os.ReadFile(final)
				if !bytes.Equal(got, payload) {
					t.Fatal("wrong final")
				}
			}
		})
	}
}

func TestPersistentDynamicAbandonThenRepublishMissingOrModifiedFinal(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprint(missing), func(t *testing.T) {
			path, final, payload := publicationFixture(t)
			value, e := publishPersistentDynamic(context.Background(), path, final)
			if e != nil {
				t.Fatal(e)
			}
			os.Remove(value.Publication.Staged)
			if missing {
				os.Remove(final)
			} else {
				os.WriteFile(final, []byte("user edit"), 0600)
			}
			if e = abandonPersistentDynamicPublication(context.Background(), path); e != nil {
				t.Fatal(e)
			}
			other := filepath.Join(filepath.Dir(final), "new.bin")
			value, e = publishPersistentDynamic(context.Background(), path, other)
			if e != nil {
				t.Fatal(e)
			}
			if len(value.RetainedPublications) != 1 || value.RetainedPublications[0].Final != final {
				t.Fatal(value)
			}
			got, _ := os.ReadFile(other)
			if !bytes.Equal(got, payload) {
				t.Fatal("wrong republish")
			}
			if !missing {
				got, _ = os.ReadFile(final)
				if string(got) != "user edit" {
					t.Fatal("old final changed")
				}
			}
		})
	}
}

func TestPersistentDynamicAssemblyIntentRejectsLaterPrefixMismatchWithoutAppend(t *testing.T) {
	path, final, payload := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(path)
	os.MkdirAll(filepath.Dir(final), 0700)
	stage := filepath.Join(filepath.Dir(final), ".sail-dynamic-publishing-late-mismatch")
	prefix := append([]byte(nil), payload[:9000]...)
	prefix[8000] ^= 1
	os.WriteFile(stage, prefix, 0600)
	value.Assembly = &dynamicAssemblyIntent{Staged: stage, Final: final}
	if e := saveDynamicWorkspaceManifest(path, value); e != nil {
		t.Fatal(e)
	}
	if _, e := publishPersistentDynamic(context.Background(), path, final); e == nil {
		t.Fatal("late mismatch accepted")
	}
	got, _ := os.ReadFile(stage)
	if !bytes.Equal(got, prefix) {
		t.Fatal("mismatched existing stage changed")
	}
}

func TestDynamicPreflightPlansAssemblyAndRemaining(t *testing.T) {
	root := t.TempDir()
	parts := filepath.Join(root, "parts")
	os.Mkdir(parts, 0700)
	same, e := sameDynamicVolume(parts, root)
	if e != nil || !same {
		t.Fatal(same, e)
	}
	if e = preflightDynamicDownloadSpace(parts, filepath.Join(root, "final", "file"), 10000, 2000); e != nil {
		t.Fatal(e)
	}
	if e = preflightDynamicDownloadSpace(parts, filepath.Join(parts, "nested", "file"), 10000, 0); e == nil {
		t.Fatal("overlap accepted")
	}
	if e = preflightDynamicDownloadSpace(parts, filepath.Join(root, "final", "file"), int64(^uint64(0)>>1), 0); e == nil {
		t.Fatal("impossible combined budget accepted")
	}
}

func TestDynamicPublicationCannotChangePersistedPlannedFinal(t *testing.T) {
	path, final, _ := publicationFixture(t)
	value, _ := readDynamicWorkspaceManifest(path)
	value.PlannedFinal = final
	if e := saveDynamicWorkspaceManifest(path, value); e != nil {
		t.Fatal(e)
	}
	if _, e := publishPersistentDynamic(context.Background(), path, filepath.Join(filepath.Dir(final), "other")); e == nil {
		t.Fatal("planned destination changed")
	}
	if _, e := publishPersistentDynamic(context.Background(), path, final); e != nil {
		t.Fatal(e)
	}
}
