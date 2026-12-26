package tstamp

import (
	"math"
	"testing"
	"time"
)

func TestISO8601AndUnix(t *testing.T) {
	if got := ISO8601(time.Time{}); got != "" {
		t.Fatalf("zero: %q", got)
	}
	if got := Unix(0, 0); got != "" {
		t.Fatalf("zero unix: %q", got)
	}
	if got := Unix(1767225600, 0); got != "2026-01-01T00:00:00.000000Z" {
		t.Fatalf("unix: %q", got)
	}
	if got := Unix(1767225600, 481000000); got != "2026-01-01T00:00:00.481000Z" {
		t.Fatalf("unix nsec: %q", got)
	}
	if got := UnixMicros(1767225600481000); got != "2026-01-01T00:00:00.481000Z" {
		t.Fatalf("micros: %q", got)
	}
	if got := Days(20454); got != "2026-01-01T00:00:00.000000Z" {
		t.Fatalf("days: %q", got)
	}
	if got := Days(0); got != "" {
		t.Fatalf("zero days: %q", got)
	}
}

func TestSyslog3164YearInference(t *testing.T) {
	ref := time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)
	got, ok := Syslog3164("Mar  1 22:14:02", ref)
	if !ok || got != time.Date(2026, 3, 1, 22, 14, 2, 0, time.UTC) {
		t.Fatalf("same year: %v %v", got, ok)
	}
	// December line read against a January mtime: the year walks back.
	ref = time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	got, ok = Syslog3164("Dec 31 23:59:59", ref)
	if !ok || got.Year() != 2025 {
		t.Fatalf("rollover: %v %v", got, ok)
	}
	// A line a few hours ahead of the reference stays in the same year.
	got, ok = Syslog3164("Jan  2 06:00:00", ref)
	if !ok || got.Year() != 2026 {
		t.Fatalf("ahead-of-ref: %v %v", got, ok)
	}
	if _, ok := Syslog3164("not a date", ref); ok {
		t.Fatal("garbage accepted")
	}
}

func TestFlexible(t *testing.T) {
	cases := map[string]string{
		"2026-03-01T22:14:02.481Z":      "2026-03-01T22:14:02.481000Z",
		"2026-03-01T22:14:02+02:00":     "2026-03-01T20:14:02.000000Z",
		"2026-03-01 22:14:02":           "2026-03-01T22:14:02.000000Z",
		"2026-03-01T22:14:02.123456":    "2026-03-01T22:14:02.123456Z",
		"2026-03-01 22:14:02.123+01:00": "2026-03-01T21:14:02.123000Z",
	}
	for in, want := range cases {
		got, ok := Flexible(in)
		if !ok || ISO8601(got) != want {
			t.Errorf("Flexible(%q) = %q ok=%v, want %q", in, ISO8601(got), ok, want)
		}
	}
	if _, ok := Flexible("Mar 1 22:14:02"); ok {
		t.Fatal("yearless form must not be Flexible")
	}
}

// TestSyslog3164InNewYearOffsets pins the PR #69 review fix: the inferred
// year is the reference instant's year on the HOST's calendar (ref.In(loc)),
// not in UTC. A +14:00 host is already in the new year while UTC is not;
// a -11:00 host is still in the old one.
func TestSyslog3164InNewYearOffsets(t *testing.T) {
	east := time.FixedZone("+14", 14*3600)
	ref := time.Date(2025, 12, 31, 23, 0, 0, 0, time.UTC) // host local: 2026-01-01T13:00+14
	got, ok := Syslog3164In("Jan  1 13:00:00", ref, east)
	if !ok || ISO8601(got) != "2025-12-31T23:00:00.000000Z" {
		t.Fatalf("+14 new-year line: %v %v", ok, ISO8601(got))
	}

	west := time.FixedZone("-11", -11*3600)
	ref = time.Date(2026, 1, 1, 5, 0, 0, 0, time.UTC) // host local: 2025-12-31T18:00-11
	got, ok = Syslog3164In("Dec 31 18:00:00", ref, west)
	if !ok || ISO8601(got) != "2026-01-01T05:00:00.000000Z" {
		t.Fatalf("-11 old-year line: %v %v", ok, ISO8601(got))
	}
}

// FuzzTimes: whatever number the evidence has for a time, its text is one that the layout
// reads back to the same time, or none. Of two, the later one never sorts first.
func FuzzTimes(f *testing.F) {
	f.Add(int64(1767225600), int64(481000000), int64(253402300799))
	f.Add(int64(first), int64(0), int64(last+1))
	f.Add(int64(math.MinInt64), int64(math.MaxInt64), int64(math.MaxInt64/86400+1))
	f.Fuzz(func(t *testing.T, sec, nsec, other int64) {
		read := func(what, s string, want time.Time) {
			if s == "" {
				return
			}
			if got, err := time.Parse(ISO8601Layout, s); err != nil || len(s) != len(ISO8601Layout) || !got.Equal(want.Truncate(time.Microsecond)) {
				t.Errorf("%s: %q is read as %v, want %v (%v)", what, s, got, want, err)
			}
		}
		nsec = max(0, nsec%1e9)
		read("seconds", Unix(sec, nsec), time.Unix(sec, nsec))
		read("days", Days(sec), time.Unix(sec*86400, 0))
		read("microseconds", UnixMicros(sec), time.UnixMicro(sec))
		if s := RFC3339Nano(time.Unix(sec, nsec)); s != "" {
			if got, err := time.Parse(time.RFC3339Nano, s); err != nil || !got.Equal(time.Unix(sec, nsec)) {
				t.Errorf("%q is read as %v (%v)", s, got, err)
			}
		}
		if a, b := Unix(sec, 0), Unix(other, 0); a != "" && b != "" && sec < other && a > b {
			t.Errorf("%q sorts behind %q", a, b)
		}
	})
}

func TestNoYearButFourDigits(t *testing.T) {
	for _, sec := range []int64{first - 1, last + 1, math.MinInt64, math.MaxInt64} {
		if got := Unix(sec, 0) + ISO8601(time.Unix(sec, 0)) + RFC3339Nano(time.Unix(sec, 0)); got != "" {
			t.Errorf("%d: %q", sec, got)
		}
	}
	if got := Unix(last, 0) + Unix(first, 0) + Days(last/86400) + Days(last/86400+1); got != "9999-12-31T23:59:59.000000Z0000-01-01T00:00:00.000000Z9999-12-31T00:00:00.000000Z" {
		t.Errorf("the first and the last time: %q", got)
	}
}
