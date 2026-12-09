package main

import (
	"testing"
	"time"
)

func TestShutdownStepCutsAPartThatDoesNotFinish(t *testing.T) {
	started := time.Now()
	if shutdownStep("test part", 50*time.Millisecond, func() { time.Sleep(2 * time.Second) }) {
		t.Fatal("a part that never finishes must be reported as cut")
	}
	if took := time.Since(started); took > time.Second {
		t.Fatalf("the cut waited %v for the part instead of leaving it", took)
	}
}

func TestShutdownStepRunsAPartThatFinishes(t *testing.T) {
	ran := false
	if !shutdownStep("test part", time.Second, func() { ran = true }) {
		t.Fatal("a part that finishes must not be cut")
	}
	if !ran {
		t.Fatal("the part must run")
	}
}

// The six-second guard in main stays the last resort: the exit's own steps have to fit inside it.
func TestShutdownBudgetsStayInsideTheGuard(t *testing.T) {
	if total := shutdownDownloadsWait + shutdownServerWait + shutdownEngineWait; total >= 6*time.Second {
		t.Fatalf("the exit steps budget %v, which the six-second guard would cut", total)
	}
}
