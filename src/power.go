package main

import "time"

// Power settings, both opt-in and off by default. They only ask the operating system to stay awake while downloads
// run, or to wake the computer shortly before a scheduled download is due. They never change power plans, never
// shut down or sleep the computer (that is the separate "when done" action), and do nothing outside Windows.
const wakeLeadSeconds = 60

// nextScheduledWake returns the unix time of the earliest future scheduled start, or 0 when none is waiting.
func nextScheduledWake(jobs []*Job, queues []*DownloadQueue, now time.Time) int64 {
	var best int64
	consider := func(t int64) {
		if t > now.Unix() && (best == 0 || t < best) {
			best = t
		}
	}
	for _, j := range jobs {
		if j.Status == "scheduled" {
			consider(j.ScheduledAt)
		}
	}
	for _, q := range queues {
		if !q.Running {
			consider(q.StartAt)
		}
		if q.Recurring != nil && q.Recurring.Enabled {
			consider(q.Recurring.NextAt / 1000)
		}
	}
	return best
}

func anyTransferRunning(jobs []*Job) bool {
	for _, j := range jobs {
		if j.Running {
			return true
		}
	}
	return false
}

// powerStep is called every scheduler tick with a.mu held.
func (a *App) powerStep(now time.Time) {
	if !powerSupported {
		return
	}
	platformKeepAwake(a.state.KeepAwake && anyTransferRunning(a.state.Jobs))
	var at int64
	if a.state.WakeForSchedule {
		if next := nextScheduledWake(a.state.Jobs, a.state.Queues, now); next > 0 {
			at = next - wakeLeadSeconds
		}
	}
	if at != a.armedWakeAt {
		a.armedWakeAt = at
		if err := platformArmWake(at); err != nil {
			sailLogC("POWER", "power: could not set the wake timer: %v", err)
		} else if at > 0 {
			sailLogC("POWER", "power: wake timer set for %s", time.Unix(at, 0).Format("2006-01-02 15:04:05"))
		}
	}
}

func (a *App) savePowerSettings(keepAwake, wake bool) error {
	oldK, oldW := a.state.KeepAwake, a.state.WakeForSchedule
	a.state.KeepAwake, a.state.WakeForSchedule = keepAwake, wake
	if e := a.save(); e != nil {
		a.state.KeepAwake, a.state.WakeForSchedule = oldK, oldW
		return e
	}
	return nil
}
