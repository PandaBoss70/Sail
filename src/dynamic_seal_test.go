package main

import (
	"context"
	"os"
	"testing"
)

func TestDynamicSealDetectsTornTailAndSameSizeMutation(t *testing.T) {
	layout, _ := initialDynamicLayout(10000, `"v1"`, 2)
	dir := t.TempDir()
	path := dynamicPartPath(dir, layout.Spans[0].ID)
	os.WriteFile(path, []byte("confirmed-prefix"), 0600)
	sealed, e := sealDynamicParts(context.Background(), dir, layout)
	if e != nil {
		t.Fatal(e)
	}
	if e = verifyDynamicSeals(context.Background(), dir, sealed); e != nil {
		t.Fatal(e)
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	f.Write([]byte("unconfirmed-tail"))
	f.Close()
	if e = verifyDynamicSeals(context.Background(), dir, sealed); e == nil {
		t.Fatal("unsynced tail trusted")
	}
	b, _ := os.ReadFile(path)
	if string(b) != "confirmed-prefixunconfirmed-tail" {
		t.Fatal("mutated retained file")
	}
	os.WriteFile(path, []byte("changed!-prefix!"), 0600)
	if e = verifyDynamicSeals(context.Background(), dir, sealed); e == nil {
		t.Fatal("same size corruption trusted")
	}
}
func TestDynamicSealEmptyMissingAndCanceled(t *testing.T) {
	layout, _ := initialDynamicLayout(1000, `"v1"`, 1)
	dir := t.TempDir()
	sealed, e := sealDynamicParts(context.Background(), dir, layout)
	if e != nil || len(sealed.Parts) != 1 || sealed.Parts[0].Size != 0 {
		t.Fatal(sealed, e)
	}
	if e = verifyDynamicSeals(context.Background(), dir, sealed); e != nil {
		t.Fatal(e)
	}
	sealed.Parts[0].ID = "bad"
	if verifyDynamicSeals(context.Background(), dir, sealed) == nil {
		t.Fatal("invalid ID")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = sealDynamicParts(ctx, dir, layout); e == nil {
		t.Fatal("cancel ignored")
	}
}
