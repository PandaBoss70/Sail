// Package main: pure, side-effect-free scheduling calculations for integration
// into Sail. This file deliberately owns no timers, jobs, persistence or OS APIs.
package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // Windows does not normally ship the IANA database.
)

// SailScheduleMissedPolicy governs a late poll. CatchUp coalesces to the latest
// occurrence in the current window, never a backlog. Skip accepts only occurrences
// no older than LateGrace. Neither policy replays a window already closed.
type SailScheduleMissedPolicy string

const (
	SailScheduleSkipMissed SailScheduleMissedPolicy = "skip"
	SailScheduleCatchUp    SailScheduleMissedPolicy = "catch_up"
)

// SailRecurringSchedule is a proposed Sail contract, not an assertion about any other program.
// Weekdays are the START date's weekdays in Timezone. Empty means every day.
// Minutes are local wall-clock minutes after midnight. A stop <= start is on
// the next local date (equal means a full local day). Without StopMinute, the
// window ends at next local midnight. All windows are [start, stop).
// Repeat is elapsed real time, not wall time. Zero means one start per window.
// DST: nonexistent wall boundaries skip that window; repeated boundaries use
// their first occurrence. Overnight windows are attributed to their start date.
type SailRecurringSchedule struct {
	Timezone     string
	Weekdays     []time.Weekday
	StartMinute  int
	StopMinute   *int
	Repeat       time.Duration
	MissedPolicy SailScheduleMissedPolicy
	LateGrace    time.Duration
}

type SailScheduleWindow struct{ Start, Stop time.Time }
type SailScheduleOccurrence struct {
	At     time.Time
	Window SailScheduleWindow
}

// SailSchedulePollResult is advisory only. A dispatcher must persist its cursor,
// enforce enable/hold state, de-duplicate by (schedule revision, occurrence.At),
// and decide independently how a stop affects currently running transfers.
type SailSchedulePollResult struct {
	Occurrence    *SailScheduleOccurrence
	DroppedMissed bool
}

func (s SailRecurringSchedule) Validate() error {
	if s.Timezone == "" {
		return errors.New("schedule timezone must be explicit")
	}
	if s.Timezone != "UTC" && !strings.Contains(s.Timezone, "/") {
		return errors.New("timezone must be UTC or an explicit IANA region/location, not Local or an abbreviation")
	}
	if _, err := time.LoadLocation(s.Timezone); err != nil {
		return fmt.Errorf("schedule timezone: %w", err)
	}
	if s.StartMinute < 0 || s.StartMinute >= 1440 {
		return errors.New("start minute must be 0..1439")
	}
	if s.StopMinute != nil && (*s.StopMinute < 0 || *s.StopMinute >= 1440) {
		return errors.New("stop minute must be 0..1439")
	}
	if s.Repeat < 0 || (s.Repeat > 0 && s.Repeat < time.Minute) {
		return errors.New("repeat must be zero or at least one minute")
	}
	if s.LateGrace < 0 {
		return errors.New("late grace cannot be negative")
	}
	if s.MissedPolicy != SailScheduleSkipMissed && s.MissedPolicy != SailScheduleCatchUp {
		return errors.New("missed policy must be explicit: skip or catch_up")
	}
	seen := map[time.Weekday]bool{}
	for _, d := range s.Weekdays {
		if d < time.Sunday || d > time.Saturday || seen[d] {
			return errors.New("weekdays must be unique values 0..6")
		}
		seen[d] = true
	}
	return nil
}

func (s SailRecurringSchedule) allows(d time.Weekday) bool {
	if len(s.Weekdays) == 0 {
		return true
	}
	for _, v := range s.Weekdays {
		if v == d {
			return true
		}
	}
	return false
}

// Resolving by observed offsets avoids time.Date's unspecified choice for a
// folded or nonexistent local time. No OS clock is read. This supports ordinary
// IANA transitions, including non-hour changes and skipped calendar dates.
func sailScheduleWall(loc *time.Location, date time.Time, minute int) (time.Time, bool) {
	y, m, d := date.Date()
	nominal := time.Date(y, m, d, minute/60, minute%60, 0, 0, time.UTC)
	offsets := map[int]bool{}
	for h := -48; h <= 48; h++ {
		_, off := nominal.Add(time.Duration(h) * time.Hour).In(loc).Zone()
		offsets[off] = true
	}
	var first time.Time
	for off := range offsets {
		v := nominal.Add(-time.Duration(off) * time.Second).In(loc)
		vy, vm, vd := v.Date()
		if vy == y && vm == m && vd == d && v.Hour() == minute/60 && v.Minute() == minute%60 {
			if first.IsZero() || v.Before(first) {
				first = v
			}
		}
	}
	return first, !first.IsZero()
}

// A UTC date carrier represents a local calendar date without normalizing a
// skipped local day before the boundary resolver sees it.
func sailScheduleDate(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 12, 0, 0, 0, time.UTC)
}
func (s SailRecurringSchedule) window(loc *time.Location, date time.Time) (SailScheduleWindow, bool) {
	if !s.allows(date.Weekday()) {
		return SailScheduleWindow{}, false
	}
	start, ok := sailScheduleWall(loc, date, s.StartMinute)
	if !ok {
		return SailScheduleWindow{}, false
	}
	endDate, endMinute := date.AddDate(0, 0, 1), 0
	if s.StopMinute != nil {
		endMinute = *s.StopMinute
		if endMinute > s.StartMinute {
			endDate = date
		}
	}
	stop, ok := sailScheduleWall(loc, endDate, endMinute)
	if !ok || !stop.After(start) {
		return SailScheduleWindow{}, false
	}
	return SailScheduleWindow{Start: start, Stop: stop}, true
}

// SailScheduleNextAfter returns the first occurrence strictly after after.
// It examines the preceding start date for overnight/repeating windows, and up
// to 370 future dates. A missing boundary skips only that date's window.
func SailScheduleNextAfter(s SailRecurringSchedule, after time.Time) (SailScheduleOccurrence, error) {
	if err := s.Validate(); err != nil {
		return SailScheduleOccurrence{}, err
	}
	if after.IsZero() || after.Year() < 1901 || after.Year() > 9997 {
		return SailScheduleOccurrence{}, errors.New("after must be a supported nonzero instant (1901..9997)")
	}
	loc, _ := time.LoadLocation(s.Timezone)
	base := sailScheduleDate(after, loc).AddDate(0, 0, -1)
	var best SailScheduleOccurrence
	for i := 0; i <= 371; i++ {
		w, ok := s.window(loc, base.AddDate(0, 0, i))
		if !ok {
			continue
		}
		at := w.Start
		if !at.After(after) {
			if s.Repeat == 0 {
				continue
			}
			n := after.Sub(at)/s.Repeat + 1
			at = at.Add(n * s.Repeat)
		}
		if !at.Before(w.Stop) {
			continue
		}
		if best.At.IsZero() || at.Before(best.At) {
			best = SailScheduleOccurrence{At: at, Window: w}
		}
		// Every future start window begins later than the best occurrence once its
		// local date is past best's local date. Keeping the bounded loop is simpler
		// and also handles unusual timezone jumps without assuming 24-hour days.
	}
	if best.At.IsZero() {
		return best, errors.New("no occurrence within 370 future dates")
	}
	return best, nil
}

// SailSchedulePoll finds at most one due occurrence in (cursor, now]. The caller
// must advance cursor to now even when no occurrence is returned. At most the
// current local date and preceding start date are relevant: catch-up is never
// allowed after a window closes. No clock, filesystem or process is accessed.
func SailSchedulePoll(s SailRecurringSchedule, cursor, now time.Time) (SailSchedulePollResult, error) {
	var result SailSchedulePollResult
	if err := s.Validate(); err != nil {
		return result, err
	}
	if cursor.IsZero() || now.IsZero() || cursor.After(now) || now.Year() < 1901 || now.Year() > 9997 {
		return result, errors.New("poll needs nonzero cursor <= now and supported year")
	}
	loc, _ := time.LoadLocation(s.Timezone)
	date := sailScheduleDate(now, loc)
	var latest SailScheduleOccurrence
	for i := -1; i <= 0; i++ {
		w, ok := s.window(loc, date.AddDate(0, 0, i))
		if !ok || now.Before(w.Start) || !now.Before(w.Stop) {
			continue
		}
		at := w.Start
		if s.Repeat > 0 {
			at = at.Add((now.Sub(at) / s.Repeat) * s.Repeat)
		}
		if !at.After(cursor) {
			continue
		}
		if latest.At.IsZero() || at.After(latest.At) {
			latest = SailScheduleOccurrence{At: at, Window: w}
		}
	}
	if latest.At.IsZero() {
		return result, nil
	}
	if s.MissedPolicy == SailScheduleSkipMissed && now.Sub(latest.At) > s.LateGrace {
		result.DroppedMissed = true
		return result, nil
	}
	result.Occurrence = &latest
	return result, nil
}

// SailScheduleNextStopAfter calculates an independent daily/weekday wall-time
// stop alarm, even when no start schedule is enabled. Weekdays here are the STOP
// date's weekdays, unlike a window's start weekdays. Repeated wall times use the
// first occurrence; missing wall times are skipped. It never stops anything.
func SailScheduleNextStopAfter(timezone string, weekdays []time.Weekday, stopMinute int, after time.Time) (time.Time, error) {
	s := SailRecurringSchedule{Timezone: timezone, Weekdays: weekdays, StartMinute: stopMinute, MissedPolicy: SailScheduleSkipMissed}
	if err := s.Validate(); err != nil {
		return time.Time{}, err
	}
	if after.IsZero() || after.Year() < 1901 || after.Year() > 9997 {
		return time.Time{}, errors.New("after must be a supported nonzero instant")
	}
	loc, _ := time.LoadLocation(timezone)
	date := sailScheduleDate(after, loc)
	for i := 0; i <= 370; i++ {
		d := date.AddDate(0, 0, i)
		if !s.allows(d.Weekday()) {
			continue
		}
		at, ok := sailScheduleWall(loc, d, stopMinute)
		if ok && at.After(after) {
			return at, nil
		}
	}
	return time.Time{}, errors.New("no stop within 370 future dates")
}
