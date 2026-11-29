package main

import (
	"testing"
	"time"
)

func TestNextScheduledWake(t *testing.T) {
	now := time.Unix(1000000, 0)
	jobs := []*Job{{Status: "scheduled", ScheduledAt: 1000500}, {Status: "scheduled", ScheduledAt: 999000}, {Status: "queued", ScheduledAt: 1000100}}
	queues := []*DownloadQueue{{Running: false, StartAt: 1000300}, {Running: true, StartAt: 1000050}, {Running: true, Recurring: &QueueRecurringPolicy{Enabled: true, NextAt: 1000200 * 1000}}}
	if got := nextScheduledWake(jobs, queues, now); got != 1000200 {
		t.Fatalf("got %d", got)
	}
	if got := nextScheduledWake(nil, nil, now); got != 0 {
		t.Fatal("nothing waiting must give 0")
	}
}

func TestPowerStepOffByDefault(t *testing.T) {
	a := testApp(t)
	if a.state.KeepAwake || a.state.WakeForSchedule {
		t.Fatal("power settings must be off by default")
	}
	a.powerStep(time.Now())
	if a.armedWakeAt != 0 {
		t.Fatal("no timer may be armed while the setting is off")
	}
}
