//go:build darwin

package main

import (
	"errors"
	"testing"
)

func TestDarwinSingleInstanceInRefusesSecondAndAllowsAfterRelease(t *testing.T) {
	dir := t.TempDir()
	release, e := singleInstanceIn(dir)
	if e != nil {
		t.Fatal(e)
	}
	if r2, e := singleInstanceIn(dir); !errors.Is(e, errAlreadyRunning) {
		if r2 != nil {
			r2()
		}
		t.Fatalf("second instance on the same folder: want errAlreadyRunning, got %v", e)
	}
	other, e := singleInstanceIn(t.TempDir())
	if e != nil {
		t.Fatalf("another data folder must not be blocked: %v", e)
	}
	other()
	release()
	again, e := singleInstanceIn(dir)
	if e != nil {
		t.Fatalf("after release: %v", e)
	}
	again()
}
