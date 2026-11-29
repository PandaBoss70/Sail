package main

import (
	"testing"
	"time"
)

func sailTestInstant(s string) time.Time {
	v, e := time.Parse(time.RFC3339, s)
	if e != nil {
		panic(e)
	}
	return v
}
func sailTestMinute(n int) *int { return &n }
func sailTestSchedule() SailRecurringSchedule {
	return SailRecurringSchedule{Timezone: "UTC", StartMinute: 9 * 60, StopMinute: sailTestMinute(17 * 60), MissedPolicy: SailScheduleSkipMissed, LateGrace: time.Minute}
}
func sailTestAt(t *testing.T, got time.Time, want string) {
	t.Helper()
	if !got.Equal(sailTestInstant(want)) {
		t.Fatalf("got %s want %s", got.Format(time.RFC3339), want)
	}
}

func TestSailScheduleDailyAndExclusiveNext(t *testing.T) {
	s := sailTestSchedule()
	cases := []struct{ after, want string }{
		{"2026-11-24T08:59:59Z", "2026-11-24T09:00:00Z"},
		{"2026-11-24T09:00:00Z", "2026-11-25T09:00:00Z"},
		{"2026-11-24T20:00:00Z", "2026-11-25T09:00:00Z"},
	}
	for _, c := range cases {
		got, e := SailScheduleNextAfter(s, sailTestInstant(c.after))
		if e != nil {
			t.Fatal(e)
		}
		sailTestAt(t, got.At, c.want)
	}
}
func TestSailScheduleSelectedWeekdays(t *testing.T) {
	s := sailTestSchedule()
	s.Weekdays = []time.Weekday{time.Monday, time.Wednesday}
	got, e := SailScheduleNextAfter(s, sailTestInstant("2026-11-24T08:00:00Z"))
	if e != nil {
		t.Fatal(e)
	}
	sailTestAt(t, got.At, "2026-11-25T09:00:00Z")
}
func TestSailScheduleOvernightAndRepeats(t *testing.T) {
	s := sailTestSchedule()
	s.StartMinute = 22 * 60
	s.StopMinute = sailTestMinute(2 * 60)
	s.Repeat = time.Hour
	s.Weekdays = []time.Weekday{time.Monday}
	got, e := SailScheduleNextAfter(s, sailTestInstant("2026-11-24T00:00:00Z"))
	if e != nil {
		t.Fatal(e)
	}
	sailTestAt(t, got.At, "2026-11-24T01:00:00Z")
	sailTestAt(t, got.Window.Start, "2026-11-23T22:00:00Z")
	sailTestAt(t, got.Window.Stop, "2026-11-24T02:00:00Z")
	got, e = SailScheduleNextAfter(s, sailTestInstant("2026-11-24T01:00:00Z"))
	if e != nil {
		t.Fatal(e)
	}
	sailTestAt(t, got.At, "2026-11-30T22:00:00Z")
}
func TestSailScheduleNoStopEndsAtMidnight(t *testing.T) {
	s := sailTestSchedule()
	s.StartMinute = 23 * 60
	s.StopMinute = nil
	s.Repeat = 30 * time.Minute
	got, e := SailScheduleNextAfter(s, sailTestInstant("2026-11-24T23:30:00Z"))
	if e != nil {
		t.Fatal(e)
	}
	sailTestAt(t, got.At, "2026-11-25T23:00:00Z")
}
func TestSailScheduleEqualStopIsFullLocalDay(t *testing.T) {
	s := sailTestSchedule()
	s.StopMinute = sailTestMinute(s.StartMinute)
	s.Repeat = 6 * time.Hour
	got, e := SailScheduleNextAfter(s, sailTestInstant("2026-11-24T21:00:00Z"))
	if e != nil {
		t.Fatal(e)
	}
	sailTestAt(t, got.At, "2026-11-25T03:00:00Z")
}
func TestSailSchedulePollMissedPolicies(t *testing.T) {
	cases := []struct {
		name              string
		policy            SailScheduleMissedPolicy
		cursor, now, want string
		dropped           bool
	}{
		{"on time", SailScheduleSkipMissed, "2026-11-24T08:00:00Z", "2026-11-24T09:00:00Z", "2026-11-24T09:00:00Z", false},
		{"grace inclusive", SailScheduleSkipMissed, "2026-11-24T08:00:00Z", "2026-11-24T09:01:00Z", "2026-11-24T09:00:00Z", false},
		{"late skipped", SailScheduleSkipMissed, "2026-11-24T08:00:00Z", "2026-11-24T09:01:01Z", "", true},
		{"late caught", SailScheduleCatchUp, "2026-11-24T08:00:00Z", "2026-11-24T12:00:00Z", "2026-11-24T09:00:00Z", false},
		{"stop exclusive", SailScheduleCatchUp, "2026-11-24T08:00:00Z", "2026-11-24T17:00:00Z", "", false},
		{"already consumed", SailScheduleCatchUp, "2026-11-24T09:00:00Z", "2026-11-24T12:00:00Z", "", false},
		{"no historical backlog", SailScheduleCatchUp, "2026-11-20T08:00:00Z", "2026-11-24T08:00:00Z", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := sailTestSchedule()
			s.MissedPolicy = c.policy
			r, e := SailSchedulePoll(s, sailTestInstant(c.cursor), sailTestInstant(c.now))
			if e != nil {
				t.Fatal(e)
			}
			if r.DroppedMissed != c.dropped {
				t.Fatal("wrong missed result")
			}
			if c.want == "" {
				if r.Occurrence != nil {
					t.Fatal("unexpected occurrence")
				}
			} else {
				if r.Occurrence == nil {
					t.Fatal("missing occurrence")
				}
				sailTestAt(t, r.Occurrence.At, c.want)
			}
		})
	}
}
func TestSailScheduleCoalescesMissedRepeat(t *testing.T) {
	s := sailTestSchedule()
	s.Repeat = time.Hour
	s.MissedPolicy = SailScheduleCatchUp
	now := sailTestInstant("2026-11-24T12:20:00Z")
	r, e := SailSchedulePoll(s, sailTestInstant("2026-11-24T08:00:00Z"), now)
	if e != nil || r.Occurrence == nil {
		t.Fatalf("%+v %v", r, e)
	}
	sailTestAt(t, r.Occurrence.At, "2026-11-24T12:00:00Z")
	r, e = SailSchedulePoll(s, now, now)
	if e != nil || r.Occurrence != nil {
		t.Fatal("cursor did not de-duplicate")
	}
}
func TestSailScheduleExplicitTimezoneAndDST(t *testing.T) {
	t.Run("Cairo winter offset", func(t *testing.T) {
		s := sailTestSchedule()
		s.Timezone = "Africa/Cairo"
		got, e := SailScheduleNextAfter(s, sailTestInstant("2026-11-24T06:00:00Z"))
		if e != nil {
			t.Fatal(e)
		}
		sailTestAt(t, got.At, "2026-11-24T07:00:00Z")
	})
	t.Run("New York gap skips window", func(t *testing.T) {
		s := sailTestSchedule()
		s.Timezone = "America/New_York"
		s.StartMinute = 150
		got, e := SailScheduleNextAfter(s, sailTestInstant("2026-03-08T05:00:00Z"))
		if e != nil {
			t.Fatal(e)
		}
		sailTestAt(t, got.At, "2026-03-09T06:30:00Z")
	})
	t.Run("New York fold first only", func(t *testing.T) {
		s := sailTestSchedule()
		s.Timezone = "America/New_York"
		s.StartMinute = 90
		got, e := SailScheduleNextAfter(s, sailTestInstant("2026-11-01T04:00:00Z"))
		if e != nil {
			t.Fatal(e)
		}
		sailTestAt(t, got.At, "2026-11-01T05:30:00Z")
		got, e = SailScheduleNextAfter(s, got.At)
		if e != nil {
			t.Fatal(e)
		}
		sailTestAt(t, got.At, "2026-11-02T06:30:00Z")
	})
	t.Run("elapsed repeats across fold", func(t *testing.T) {
		s := sailTestSchedule()
		s.Timezone = "America/New_York"
		s.StartMinute = 30
		s.StopMinute = sailTestMinute(180)
		s.Repeat = time.Hour
		got, e := SailScheduleNextAfter(s, sailTestInstant("2026-11-01T05:30:00Z"))
		if e != nil {
			t.Fatal(e)
		}
		sailTestAt(t, got.At, "2026-11-01T06:30:00Z")
		sailTestAt(t, got.Window.Stop, "2026-11-01T08:00:00Z")
	})
	t.Run("Lord Howe half hour gap", func(t *testing.T) {
		s := sailTestSchedule()
		s.Timezone = "Australia/Lord_Howe"
		s.StartMinute = 135
		got, e := SailScheduleNextAfter(s, sailTestInstant("2026-10-03T12:00:00Z"))
		if e != nil {
			t.Fatal(e)
		}
		sailTestAt(t, got.At, "2026-10-04T15:15:00Z")
	})
	t.Run("skipped Samoa date", func(t *testing.T) {
		s := sailTestSchedule()
		s.Timezone = "Pacific/Apia"
		got, e := SailScheduleNextAfter(s, sailTestInstant("2011-12-29T20:00:00Z"))
		if e != nil {
			t.Fatal(e)
		}
		sailTestAt(t, got.At, "2011-12-30T19:00:00Z")
	})
}
func TestSailScheduleStopIndependent(t *testing.T) {
	got, e := SailScheduleNextStopAfter("UTC", []time.Weekday{time.Tuesday}, 120, sailTestInstant("2026-11-24T02:00:00Z"))
	if e != nil {
		t.Fatal(e)
	}
	sailTestAt(t, got, "2026-12-01T02:00:00Z")
	got, e = SailScheduleNextStopAfter("America/New_York", nil, 150, sailTestInstant("2026-03-08T05:00:00Z"))
	if e != nil {
		t.Fatal(e)
	}
	sailTestAt(t, got, "2026-03-09T06:30:00Z")
}
func TestSailScheduleRejectsInvalid(t *testing.T) {
	mutations := []func(*SailRecurringSchedule){
		func(s *SailRecurringSchedule) { s.Timezone = "Local" },
		func(s *SailRecurringSchedule) { s.Timezone = "EST" },
		func(s *SailRecurringSchedule) { s.Timezone = "" }, func(s *SailRecurringSchedule) { s.Timezone = "not/a_zone" },
		func(s *SailRecurringSchedule) { s.StartMinute = -1 }, func(s *SailRecurringSchedule) { s.StartMinute = 1440 },
		func(s *SailRecurringSchedule) { s.StopMinute = sailTestMinute(1440) }, func(s *SailRecurringSchedule) { s.Repeat = -1 },
		func(s *SailRecurringSchedule) { s.Repeat = time.Second }, func(s *SailRecurringSchedule) { s.LateGrace = -1 },
		func(s *SailRecurringSchedule) { s.MissedPolicy = "" }, func(s *SailRecurringSchedule) { s.Weekdays = []time.Weekday{8} },
		func(s *SailRecurringSchedule) { s.Weekdays = []time.Weekday{1, 1} },
	}
	for i, m := range mutations {
		s := sailTestSchedule()
		m(&s)
		if s.Validate() == nil {
			t.Fatalf("mutation %d accepted", i)
		}
	}
	s := sailTestSchedule()
	if _, e := SailScheduleNextAfter(s, time.Time{}); e == nil {
		t.Fatal("zero accepted")
	}
	if _, e := SailSchedulePoll(s, time.Now(), time.Time{}); e == nil {
		t.Fatal("bad cursor accepted")
	}
}
func FuzzSailScheduleNextInvariant(f *testing.F) {
	f.Add(int64(1795500000), uint16(540), uint16(1020), uint16(60))
	f.Fuzz(func(t *testing.T, sec int64, start, stop, repeat uint16) {
		sec = 1577836800 + int64(uint64(sec)%315360000)
		s := sailTestSchedule()
		s.StartMinute = int(start % 1440)
		s.StopMinute = sailTestMinute(int(stop % 1440))
		s.Repeat = time.Duration(repeat%1441) * time.Minute
		after := time.Unix(sec, 0)
		got, e := SailScheduleNextAfter(s, after)
		if e != nil {
			t.Fatal(e)
		}
		if !got.At.After(after) || got.At.Before(got.Window.Start) || !got.At.Before(got.Window.Stop) {
			t.Fatal("invalid occurrence bounds")
		}
		if s.Repeat > 0 && got.At.Sub(got.Window.Start)%s.Repeat != 0 {
			t.Fatal("off cadence")
		}
	})
}
