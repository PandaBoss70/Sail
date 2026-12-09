package main

import (
	"sync"
	"sync/atomic"
	"testing"
)

// The window close and the tray's Exit can both ask for the exit; the shutdown must still run once.
func TestDesktopExitRunsOnce(t *testing.T) {
	var runs atomic.Int32
	exit := desktopExitFunc(func() { runs.Add(1) })
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			exit()
		}()
	}
	wg.Wait()
	exit()
	if got := runs.Load(); got != 1 {
		t.Fatalf("the desktop exit ran %d times, want 1", got)
	}
}

// The tray asks for the exit through this request, so it must exist while the window is open and be gone after.
func TestSailExitRequestFollowsTheWindow(t *testing.T) {
	if sailExitRequest() != nil {
		t.Fatal("an exit request was installed before the desktop was open")
	}
	ran := false
	setSailExitRequest(func() { ran = true })
	exit := sailExitRequest()
	if exit == nil {
		t.Fatal("the tray cannot ask for the exit while the window is open")
	}
	exit()
	if !ran {
		t.Fatal("the exit request the tray runs did not run the exit")
	}
	setSailExitRequest(nil)
	if sailExitRequest() != nil {
		t.Fatal("the exit request outlived the window")
	}
}
