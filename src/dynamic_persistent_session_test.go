package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPersistentDynamicRecoveryThenSessionExact(t *testing.T) {
	payload := bytes.Repeat([]byte("persistent-session"), 100000)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	root := t.TempDir()
	source := filepath.Join(root, "source")
	os.Mkdir(source, 0700)
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 2)
	first := dynamicPartPath(source, layout.Spans[0].ID)
	os.WriteFile(first, payload[:50000], 0600)
	checkpoint, e := sealDynamicParts(context.Background(), source, layout)
	if e != nil {
		t.Fatal(e)
	}
	f, _ := os.OpenFile(first, os.O_WRONLY|os.O_APPEND, 0600)
	f.Write([]byte("unconfirmed-tail"))
	f.Close()
	path := filepath.Join(root, "control", "manifest.json")
	if e = saveDynamicWorkspaceManifest(path, dynamicWorkspaceManifest{Version: 1, Directory: source, Checkpoint: checkpoint}); e != nil {
		t.Fatal(e)
	}
	recovered, e := recoverDynamicWorkspace(context.Background(), path, filepath.Join(root, "recovery-parent"))
	if e != nil {
		t.Fatal(e)
	}
	result, e := runPersistentDynamicSession(context.Background(), path, confirmedDynamicConfig{Workers: 2, MinimumSplit: 65536, MaximumRequests: 64, Client: server.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	}})
	if e != nil {
		t.Fatal(e)
	}
	saved, e := readDynamicWorkspaceManifest(path)
	if e != nil || saved.Directory != recovered.Directory || settingsToken(saved.Checkpoint) != settingsToken(result) {
		t.Fatal(e, saved)
	}
	if e = verifyDynamicSeals(context.Background(), saved.Directory, saved.Checkpoint); e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(root, "final-output", "assembled")
	if _, e = publishPersistentDynamic(context.Background(), path, target); e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(target)
	if !bytes.Equal(got, payload) {
		t.Fatal("persistent recovery session bytes differ")
	}
	if e = cleanupPersistentDynamic(context.Background(), path); e != nil {
		t.Fatal(e)
	}
	original, _ := os.ReadFile(first)
	if !bytes.Equal(original, append(append([]byte{}, payload[:50000]...), []byte("unconfirmed-tail")...)) {
		t.Fatal("recovery changed original")
	}
}
func TestDynamicPlainPathRejectsSymlinkAlias(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	os.Mkdir(real, 0700)
	alias := filepath.Join(root, "alias")
	if e := os.Symlink(real, alias); e != nil {
		t.Fatal(e)
	}
	if _, e := ownDynamicWorkspace(filepath.Join(alias, "nested")); e == nil {
		t.Fatal("symlink workspace accepted")
	}
	if e := saveDynamicWorkspaceManifest(filepath.Join(alias, "manifest.json"), dynamicWorkspaceManifest{}); e == nil {
		t.Fatal("symlink manifest accepted")
	}
}
func TestProbedSessionRefusesLiveWorkspaceBeforeHEAD(t *testing.T) {
	dir := t.TempDir()
	release, e := ownDynamicWorkspace(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	hits := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++; w.WriteHeader(500) }))
	defer s.Close()
	_, e = runProbedConfirmedDynamic(context.Background(), confirmedDynamicConfig{Directory: dir, Client: s.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", s.URL, nil)
	}})
	if e == nil || hits != 0 {
		t.Fatal(e, hits)
	}
}

func TestDynamicRecoveryTracksOriginalSource(t *testing.T) {
	path, _, _ := publicationFixture(t)
	before, e := readDynamicWorkspaceManifest(path)
	if e != nil {
		t.Fatal(e)
	}
	f, e := os.OpenFile(dynamicPartPath(before.Directory, before.Checkpoint.Parts[0].ID), os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	f.Write([]byte("tail"))
	f.Close()
	after, e := recoverDynamicWorkspace(context.Background(), path, filepath.Join(t.TempDir(), "recover"))
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, retained := range after.RetainedRecoveryDirectories {
		found = found || retained == before.Directory
	}
	if !found {
		t.Fatal("source path lost", after)
	}
}
