package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRetryPublishLinksTheHandleNotTheStageName(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("handle-bound publish is verified on Linux only")
	}
	a := testApp(t)
	dir := t.TempDir()
	stage := ".sail-x.part"
	f, err := openExclusiveStage(dir, stage)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.WriteString("real bytes")
	// A foreign file takes over the stage name after the attempt wrote its bytes.
	os.Rename(filepath.Join(dir, stage), filepath.Join(dir, "moved-aside"))
	os.WriteFile(filepath.Join(dir, stage), []byte("foreign"), 0600)
	j := &Job{ID: "x", Status: "running", Total: 10}
	final := filepath.Join(dir, "out.bin")
	linked, err := a.publishRetryStage(context.Background(), j, f, final)
	if err != nil || !linked {
		t.Fatal(linked, err)
	}
	if b, _ := os.ReadFile(final); string(b) != "real bytes" {
		t.Fatalf("published %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, stage)); string(b) != "foreign" {
		t.Fatal("foreign file at the stage name was touched")
	}
	if j.Status != "complete" || j.PublishReceipt == nil || j.PublishReceipt.Size != 10 {
		t.Fatal(j.Status, j.PublishReceipt)
	}
}

func TestRetryPublishNeverReplacesExistingFinal(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip()
	}
	a := testApp(t)
	dir := t.TempDir()
	f, _ := openExclusiveStage(dir, ".sail-y.part")
	defer f.Close()
	f.WriteString("0123456789")
	final := filepath.Join(dir, "out.bin")
	os.WriteFile(final, []byte("owner file"), 0600)
	j := &Job{ID: "y", Status: "running", Total: 10}
	linked, err := a.publishRetryStage(context.Background(), j, f, final)
	if err == nil || linked || j.Status == "complete" {
		t.Fatal("must refuse", linked, err, j.Status)
	}
	if b, _ := os.ReadFile(final); string(b) != "owner file" {
		t.Fatal("existing file changed")
	}
	if _, e := os.Stat(filepath.Join(dir, ".sail-y.part")); e != nil {
		t.Fatal("stage was removed")
	}
}

func TestRetryPublishSaveFailureAfterLinkKeepsPublishedFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip()
	}
	a := testApp(t)
	dir := t.TempDir()
	f, _ := openExclusiveStage(dir, ".sail-z.part")
	defer f.Close()
	f.WriteString("0123456789")
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700) // makes save fail
	j := &Job{ID: "z", Status: "running", Total: 10}
	final := filepath.Join(dir, "out.bin")
	linked, err := a.publishRetryStage(context.Background(), j, f, final)
	if err == nil || !linked {
		t.Fatal("expected linked with a commit error", linked, err)
	}
	if j.Status == "complete" {
		t.Fatal("must not report complete when the state was not saved")
	}
	if b, _ := os.ReadFile(final); string(b) != "0123456789" {
		t.Fatalf("published file changed: %q", b)
	}
}

func TestRetryPublishCancelBeforeLinkPublishesNothing(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip()
	}
	a := testApp(t)
	dir := t.TempDir()
	f, _ := openExclusiveStage(dir, ".sail-c.part")
	defer f.Close()
	f.WriteString("0123456789")
	j := &Job{ID: "c", Status: "canceled", Total: 10}
	final := filepath.Join(dir, "out.bin")
	linked, err := a.publishRetryStage(context.Background(), j, f, final)
	if err == nil || linked {
		t.Fatal(linked, err)
	}
	if _, e := os.Lstat(final); e == nil {
		t.Fatal("canceled job published a file")
	}
}
