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

func TestPublishCrossVolumeNoOverwriteAndRecovery(t *testing.T) {
	a := testApp(t)
	src := filepath.Join(t.TempDir(), "source")
	data := bytes.Repeat([]byte("verified"), 10000)
	os.WriteFile(src, data, 0600)
	dest := filepath.Join(t.TempDir(), "dest")
	j := &Job{ID: "pub", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	if e := a.publishFile(context.Background(), j, src, dest); e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal("wrong final")
	}
	if _, e := os.Stat(src); !os.IsNotExist(e) {
		t.Fatal("source not cleaned", e)
	}
	os.WriteFile(src, []byte("other"), 0600)
	j.Status = "downloading"
	if e := a.publishFile(context.Background(), j, src, dest); e == nil {
		t.Fatal("overwrote")
	}
	got, _ = os.ReadFile(src)
	if string(got) != "other" {
		t.Fatal("lost source")
	}
}
func TestPublishReceiptResumeBeforeAndAfterLink(t *testing.T) {
	for _, linked := range []bool{false, true} {
		t.Run(map[bool]string{false: "prelink", true: "postlink"}[linked], func(t *testing.T) {
			a := testApp(t)
			source := filepath.Join(t.TempDir(), "src")
			staged := filepath.Join(t.TempDir(), "stage")
			final := filepath.Join(filepath.Dir(staged), "final")
			os.WriteFile(source, []byte("bytes"), 0600)
			os.WriteFile(staged, []byte("bytes"), 0600)
			sum, n, _ := fileDigest(context.Background(), source)
			p := &FilePublishReceipt{Source: source, Staged: staged, Final: final, Size: n, SHA256: sum}
			j := &Job{ID: "j", Status: "finalizing", PublishReceipt: p}
			a.state.Jobs = []*Job{j}
			a.save()
			if linked {
				os.Link(staged, final)
			}
			b, e := newApp(a.dir)
			if e != nil {
				t.Fatal(e)
			}
			b.state.Jobs[0].Status = "downloading"
			ok, e := b.recoverPublished(context.Background(), b.state.Jobs[0])
			if e != nil || !ok || b.state.Jobs[0].Status != "complete" {
				t.Fatal(ok, e)
			}
			got, _ := os.ReadFile(final)
			if string(got) != "bytes" {
				t.Fatal("bad final")
			}
		})
	}
}
func TestPublishFailurePreservesSource(t *testing.T) {
	a := testApp(t)
	source := filepath.Join(t.TempDir(), "source")
	os.WriteFile(source, []byte("retain"), 0600)
	final := filepath.Join(t.TempDir(), "final")
	j := &Job{ID: "j", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	a.dir = filepath.Join(t.TempDir(), "absent")
	if e := a.publishFile(context.Background(), j, source, final); e == nil {
		t.Fatal("bad save accepted")
	}
	if _, e := os.Stat(final); !os.IsNotExist(e) {
		t.Fatal("published before receipt")
	}
	got, _ := os.ReadFile(source)
	if string(got) != "retain" {
		t.Fatal("source lost")
	}
}
func TestTempFolderCapturedOnlyNewJobs(t *testing.T) {
	a := testApp(t)
	old := prepareTest(t, a, "old.zip")
	folder := t.TempDir()
	if e := a.saveTemporaryFolder(folder); e != nil {
		t.Fatal(e)
	}
	newJob := prepareTest(t, a, "new.zip")
	_, oldPart := a.paths(old)
	_, newPart := a.paths(newJob)
	if old.TempFolder != "" || filepath.Dir(oldPart) != old.Folder || filepath.Dir(newPart) != folder {
		t.Fatal("paths migrated")
	}
}
func TestPublishActualDifferentFilesystem(t *testing.T) {
	d, e := os.MkdirTemp("/dev/shm", "sail-publish-")
	if e != nil {
		t.Skip(e)
	}
	defer os.RemoveAll(d)
	a := testApp(t)
	src := filepath.Join(d, "src")
	data := bytes.Repeat([]byte("cross-device"), 30000)
	os.WriteFile(src, data, 0600)
	final := filepath.Join(t.TempDir(), "result")
	j := &Job{ID: "cross", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	if e = a.publishFile(context.Background(), j, src, final); e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(final)
	if !bytes.Equal(got, data) {
		t.Fatal("copy differs")
	}
}
func TestPublishCorruptReceiptAndCancel(t *testing.T) {
	a := testApp(t)
	source := filepath.Join(t.TempDir(), "src")
	staged := filepath.Join(t.TempDir(), "stage")
	final := filepath.Join(t.TempDir(), "final")
	os.WriteFile(source, []byte("source"), 0600)
	os.WriteFile(final, []byte("intruder"), 0600)
	sum, n, _ := fileDigest(context.Background(), source)
	j := &Job{ID: "j", Status: "downloading", PublishReceipt: &FilePublishReceipt{Source: source, Staged: staged, Final: final, Size: n, SHA256: sum}}
	a.state.Jobs = []*Job{j}
	if _, e := a.recoverPublished(context.Background(), j); e == nil {
		t.Fatal("accepted mismatched final")
	}
	got, _ := os.ReadFile(source)
	if string(got) != "source" {
		t.Fatal("lost source")
	}
	j.PublishReceipt = nil
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := a.publishFile(ctx, j, source, filepath.Join(t.TempDir(), "other")); e == nil {
		t.Fatal("ignored cancel")
	}
	got, _ = os.ReadFile(source)
	if string(got) != "source" {
		t.Fatal("lost canceled source")
	}
}

func TestSeparateTempDirectAndParallelActual(t *testing.T) {
	for _, connections := range []int{1, 4} {
		t.Run(string(rune('0'+connections)), func(t *testing.T) {
			a := testApp(t)
			data := bytes.Repeat([]byte("actualdownload"), 100000)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", "\"temp\"")
				http.ServeContent(w, r, "fixture.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
			}))
			defer srv.Close()
			temp := t.TempDir()
			j := &Job{ID: "temp", URL: srv.URL, Name: "fixture.bin", Folder: a.state.Folder, TempFolder: temp, Status: "downloading", Running: true}
			a.state.Jobs = []*Job{j}
			a.state.MaxConnections = connections
			a.download(context.Background(), j)
			if j.Status != "complete" {
				t.Fatal(j.Error)
			}
			final, part := a.paths(j)
			got, _ := os.ReadFile(final)
			if !bytes.Equal(got, data) {
				t.Fatal("final mismatch")
			}
			if filepath.Dir(part) != temp {
				t.Fatal("wrong temp")
			}
			if _, e := os.Stat(part); !os.IsNotExist(e) {
				t.Fatal("partial not cleaned", e)
			}
		})
	}
}
func TestPublishIncompletePreReceiptStagePreservedAndRebuilt(t *testing.T) {
	a := testApp(t)
	source := filepath.Join(t.TempDir(), "src")
	dest := filepath.Join(t.TempDir(), "final")
	os.WriteFile(source, []byte("fullsource"), 0600)
	stage := filepath.Join(filepath.Dir(dest), ".sail-j.publishing")
	os.WriteFile(stage, []byte("short"), 0600)
	j := &Job{ID: "j", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	if e := a.publishFile(context.Background(), j, source, dest); e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(dest)
	if string(got) != "fullsource" {
		t.Fatal("wrong final")
	}
	preserved, e := filepath.Glob(filepath.Join(filepath.Dir(dest), ".sail-j-preserved-*", "publishing-data"))
	if e != nil || len(preserved) != 1 {
		t.Fatal(preserved, e)
	}
	got, _ = os.ReadFile(preserved[0])
	if string(got) != "short" {
		t.Fatal("destroyed stale stage")
	}
}
