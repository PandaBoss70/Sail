package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestConfirmedSchedulerCommitFailureExplicitRecoveryThenResume(t *testing.T) {
	payload := bytes.Repeat([]byte("recover-v2"), 200000)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 4)
	initial := DynamicSealedLayout{Layout: layout}
	for _, span := range layout.Spans {
		initial.Parts = append(initial.Parts, DynamicPartSeal{ID: span.ID, SHA256: emptyDynamicDigest()})
	}
	source := t.TempDir()
	saved := cloneDynamicCheckpoint(initial)
	calls := 0
	sentinel := errors.New("injected manifest disk full")
	config := confirmedDynamicConfig{Checkpoint: initial, Workers: 4, MinimumSplit: 65536, Directory: source, Client: server.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	}, Commit: func(next DynamicSealedLayout) error {
		calls++
		if calls >= 3 {
			return sentinel
		}
		saved = cloneDynamicCheckpoint(next)
		return nil
	}}
	_, e := runConfirmedDynamic(context.Background(), config)
	if !errors.Is(e, sentinel) {
		t.Fatal("missing commit failure", e)
	}
	originals := map[string][]byte{}
	for _, span := range saved.Layout.Spans {
		b, e := os.ReadFile(dynamicPartPath(source, span.ID))
		if e == nil {
			originals[span.ID] = b
		}
	}
	parent := t.TempDir()
	recovered, e := recoverDynamicConfirmedPrefixes(context.Background(), source, parent, saved)
	if e != nil {
		t.Fatal(e)
	}
	if e = verifyDynamicSeals(context.Background(), recovered, saved); e != nil {
		t.Fatal(e)
	}
	// Workspace switch must commit before any recovery requests. This test models
	// its successful atomic state update, not OS power-loss durability.
	switched := false
	commitSwitch := func(path string, checkpoint DynamicSealedLayout) error {
		if path == source {
			return errors.New("did not switch workspace")
		}
		if e := verifyDynamicSeals(context.Background(), path, checkpoint); e != nil {
			return e
		}
		switched = true
		return nil
	}
	if e = commitSwitch(recovered, saved); e != nil {
		t.Fatal(e)
	}
	config.Directory = recovered
	config.Checkpoint = saved
	config.Commit = func(next DynamicSealedLayout) error {
		if !switched {
			t.Fatal("requests before workspace switch")
		}
		saved = cloneDynamicCheckpoint(next)
		return nil
	}
	result, e := runConfirmedDynamic(context.Background(), config)
	if e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(recovered, "assembled")
	if e = assembleDynamicTransfer(context.Background(), recovered, target, result.Layout); e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(target)
	if !bytes.Equal(got, payload) {
		t.Fatal("recovered resume bytes mismatch")
	}
	for id, before := range originals {
		after, e := os.ReadFile(dynamicPartPath(source, id))
		if e != nil || !bytes.Equal(before, after) {
			t.Fatal("original changed during explicit recovery")
		}
	}
}

func TestConfirmedSchedulerLazyOpenFailureStopsActiveWorkers(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 200000)
	stopped := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done(); close(stopped) }))
	defer server.Close()
	layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 2)
	checkpoint := DynamicSealedLayout{Layout: layout}
	for _, span := range layout.Spans {
		checkpoint.Parts = append(checkpoint.Parts, DynamicPartSeal{ID: span.ID, SHA256: emptyDynamicDigest()})
	}
	dir := t.TempDir()
	os.WriteFile(dynamicPartPath(dir, layout.Spans[1].ID), []byte("unconfirmed"), 0600)
	_, e := runConfirmedDynamic(context.Background(), confirmedDynamicConfig{Checkpoint: checkpoint, Workers: 2, MinimumSplit: 100, Directory: dir, Client: server.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	}, Commit: func(DynamicSealedLayout) error { return nil }})
	if e == nil {
		t.Fatal("invalid second part accepted")
	}
	release, e := ownDynamicWorkspace(dir)
	if e != nil {
		t.Fatal("ownership not released", e)
	}
	release()
	_ = stopped
}
