package main

import (
	"testing"
	"time"
)

func TestForceStopCancelsTimedStartAndForce(t *testing.T) {
	e := &torrentEngine{forced: map[string]bool{"h": true}}
	e.ScheduleStart("h", time.Hour)
	if e.sched["h"] == nil {
		t.Fatal("timer not kept")
	}
	e.ForceStop("h")
	if e.sched["h"] != nil || e.forced["h"] {
		t.Fatal("force stop left a timed start or the forced flag")
	}
}
