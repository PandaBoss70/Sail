package main

import (
	"context"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServerDateFIFORefusedWithoutBlocking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fifo")
	if e := unix.Mkfifo(path, 0600); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { _, e := openServerDateStage(path); done <- e }()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("FIFO accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("FIFO blocked")
	}
}
func TestServerDatePreservesAccessNanosAtWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stage")
	os.WriteFile(path, []byte("data"), 0600)
	f, e := openServerDateStage(path)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	at := time.Unix(1700000000, 123456789)
	if e = os.Chtimes(path, at, at); e != nil {
		t.Fatal(e)
	}
	if e = setOpenFileServerDate(f, time.Unix(784111777, 0)); e != nil {
		t.Fatal(e)
	}
	st := &unix.Stat_t{}
	unix.Fstat(int(f.Fd()), st)
	if st.Atim.Nano() != at.UnixNano() {
		t.Fatal("access nanos changed", st.Atim)
	}
}

func TestServerDateInstallUsesVerifiedHandleAfterPathSwap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stage")
	os.WriteFile(path, []byte("verified"), 0600)
	sum, n, _ := fileDigest(context.Background(), path)
	f, e := openVerifiedServerDateStage(context.Background(), path, &FilePublishReceipt{Size: n, SHA256: sum})
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	os.Rename(path, path+".original")
	os.WriteFile(path, []byte("attacker"), 0600)
	final := path + ".final"
	if e = linkOpenServerDateStage(f, path, final); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(final)
	if string(b) != "verified" {
		t.Fatal("installed replacement", string(b))
	}
}
