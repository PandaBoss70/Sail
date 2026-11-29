package main

import (
	"errors"
	"time"
)

type QueueRecurringPolicy struct {
	Enabled        bool
	Schedule       SailRecurringSchedule
	NextAt         int64
	StopAt         int64
	LastOccurrence int64
	Error          string
}

// Caller holds a.mu. Enable schedules only future occurrences, never dispatches now.
func (a *App) setQueueRecurring(id string, policy *QueueRecurringPolicy, now time.Time) error {
	q := a.queueByID(id)
	if q == nil {
		return errors.New("Queue not found")
	}
	if policy == nil {
		return errors.New("Schedule configuration is required")
	}
	if len(policy.Schedule.Weekdays) > 7 || len(policy.Schedule.Timezone) > 128 {
		return errors.New("Check schedule times and weekdays.")
	}
	if e := policy.Schedule.Validate(); e != nil {
		return errors.New("Check schedule configuration and timezone.")
	}
	next := *policy
	next.Schedule.Weekdays = append([]time.Weekday(nil), policy.Schedule.Weekdays...)
	if policy.Schedule.StopMinute != nil {
		m := *policy.Schedule.StopMinute
		next.Schedule.StopMinute = &m
	}
	next.LastOccurrence = 0
	next.StopAt = 0
	next.Error = ""
	if next.Enabled {
		if e := next.Schedule.Validate(); e != nil {
			return e
		}
		at, e := SailScheduleNextAfter(next.Schedule, now)
		if e != nil {
			return e
		}
		next.NextAt = at.At.UnixMilli()
	} else {
		next.NextAt = 0
	}
	rollback := a.stateRollback()
	clearScheduledBatch(a, q.ID)
	old := q.Recurring
	oldRunning, oldStart, oldPaused := q.Running, q.StartAt, a.state.QueuePaused
	q.Recurring = &next
	if next.Enabled {
		q.Running = false
		q.StartAt = 0
		if q.ID == "main" {
			a.state.QueuePaused = true
		}
	}
	if e := a.save(); e != nil {
		rollback()
		q.Recurring = old
		q.Running = oldRunning
		q.StartAt = oldStart
		a.state.QueuePaused = oldPaused
		return e
	}
	return nil
}

// Caller holds a.mu. Persist transitions before invoking cancellation or dispatch.
func (a *App) processRecurringQueues(now time.Time) {
	for _, q := range a.state.Queues {
		p := q.Recurring
		if p == nil || !p.Enabled {
			continue
		}
		if p.StopAt > 0 && now.UnixMilli() >= p.StopAt {
			old := *p
			oldRunning, oldPaused := q.Running, a.state.QueuePaused
			statuses := map[*Job]string{}
			var stop []*Job
			p.StopAt = 0
			q.Running = false
			if q.ID == "main" {
				a.state.QueuePaused = true
			}
			for _, j := range a.state.Jobs {
				if j.QueueID == q.ID && j.Running && j.Status != "complete" {
					statuses[j] = j.Status
					j.Status = "paused"
					stop = append(stop, j)
				}
			}
			if e := a.save(); e != nil {
				*p = old
				q.Running = oldRunning
				a.state.QueuePaused = oldPaused
				for j, status := range statuses {
					j.Status = status
				}
				continue
			}
			for _, j := range stop {
				if j.cancel != nil {
					j.cancel()
				}
			}
		}
		if p.NextAt <= 0 || now.UnixMilli() < p.NextAt {
			continue
		}
		result, e := SailSchedulePoll(p.Schedule, time.UnixMilli(p.NextAt).Add(-time.Nanosecond), now)
		next, nextErr := SailScheduleNextAfter(p.Schedule, now)
		rollback := a.stateRollback()
		old := *p
		oldRunning, oldPaused := q.Running, a.state.QueuePaused
		if e != nil || nextErr != nil {
			p.Enabled = false
			p.Error = "Schedule could not be calculated"
			p.NextAt = 0
		} else {
			p.NextAt = next.At.UnixMilli()
			if result.Occurrence != nil && result.Occurrence.At.UnixMilli() != p.LastOccurrence {
				releaseScheduledBatch(a, q.ID)
				p.LastOccurrence = result.Occurrence.At.UnixMilli()
				q.Running = true
				if q.ID == "main" {
					a.state.QueuePaused = false
				}
				if p.Schedule.StopMinute != nil {
					p.StopAt = result.Occurrence.Window.Stop.UnixMilli()
				}
			}
		}
		if e := a.save(); e != nil {
			rollback()
			*p = old
			q.Running = oldRunning
			a.state.QueuePaused = oldPaused
		}
	}
}

// Caller holds a.mu. An explicit manual hold/stop/start/single schedule wins.
func disableQueueRecurring(q *DownloadQueue) {
	if q.Recurring != nil {
		copy := *q.Recurring
		copy.Enabled = false
		copy.NextAt = 0
		copy.StopAt = 0
		q.Recurring = &copy
	}
}

// Explicit per-entry consent is required before a scheduled occurrence releases a batch.
func releaseScheduledBatch(a *App, id string) {
	for _, j := range a.state.Jobs {
		if j.QueueID == id && j.BatchHeld && j.BatchReleaseScheduled {
			j.BatchHeld = false
			j.BatchReleaseScheduled = false
		}
	}
}

func clearScheduledBatch(a *App, id string) {
	for _, j := range a.state.Jobs {
		if j.QueueID == id {
			j.BatchReleaseScheduled = false
		}
	}
}
