package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestDarwinServerDateSetsModTimeKeepsAccessTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stage")
	os.WriteFile(path, []byte("data"), 0600)
	at := time.Unix(1700000000, 123456000) // microsecond precision: futimes cannot carry finer access times
	if e := os.Chtimes(path, at, at); e != nil {
		t.Fatal(e)
	}
	f, e := openServerDateStage(path)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	when := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	if e = setOpenFileServerDate(f, when); e != nil {
		t.Fatal(e)
	}
	st := &unix.Stat_t{}
	if e = unix.Fstat(int(f.Fd()), st); e != nil {
		t.Fatal(e)
	}
	if got := time.Unix(st.Mtim.Unix()); !got.Equal(when) {
		t.Fatalf("modification time %v, want %v", got, when)
	}
	if got := time.Unix(st.Atim.Unix()); !got.Equal(at) {
		t.Fatalf("access time changed to %v, want %v", got, at)
	}
}

func TestDarwinServerDateRefusesHardLinkedStage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stage")
	os.WriteFile(path, []byte("data"), 0600)
	f, e := os.OpenFile(path, os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if e = os.Link(path, filepath.Join(dir, "second")); e != nil {
		t.Fatal(e)
	}
	if e = setOpenFileServerDate(f, time.Unix(784111777, 0)); e == nil {
		t.Fatal("server date applied to a stage with two names")
	}
	if g, e := openServerDateStage(path); e == nil {
		g.Close()
		t.Fatal("hard-linked stage opened for server date")
	}
}
