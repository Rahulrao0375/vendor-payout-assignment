package domain

import (
	"errors"
	"testing"
	"time"
)

func TestParseWeek(t *testing.T) {
	tests := []struct{ label, start, end string }{
		{"2026-W47", "2026-11-16", "2026-11-23"},
		{"2020-W53", "2020-12-28", "2021-01-04"},
		{"2021-W01", "2021-01-04", "2021-01-11"},
		{"2026-W53", "2026-12-28", "2027-01-04"},
		{"2015-W01", "2014-12-29", "2015-01-05"},
		{"2024-W09", "2024-02-26", "2024-03-04"},
		{"0001-W01", "0001-01-01", "0001-01-08"},
	}
	for _, test := range tests {
		t.Run(test.label, func(t *testing.T) {
			week, err := ParseWeek(test.label)
			if err != nil {
				t.Fatal(err)
			}
			if week.Label != test.label || week.Start.Format(time.DateOnly) != test.start || week.End.Format(time.DateOnly) != test.end {
				t.Fatalf("got %+v; want %s [%s,%s)", week, test.label, test.start, test.end)
			}
			if week.Start.Location() != time.UTC || week.Start.Weekday() != time.Monday || week.Start.Hour() != 0 || week.Start.Minute() != 0 || week.Start.Second() != 0 || week.Start.Nanosecond() != 0 {
				t.Errorf("start is not Monday midnight UTC: %v", week.Start)
			}
			if week.End.Sub(week.Start) != 7*24*time.Hour {
				t.Error("week must be exactly seven UTC days")
			}
			if !week.End.Add(-time.Nanosecond).Before(week.End) || week.End.Add(-time.Nanosecond).Weekday() != time.Sunday {
				t.Error("exclusive end must follow all of Sunday")
			}
		})
	}
}

func TestParseWeekRejectsInvalidLabels(t *testing.T) {
	for _, label := range []string{"", "2026", "2026-W", "2026-W1", "2026-W001", "2026-W00", "2026-W54", "2021-W53", "2025-W53", "0000-W01", "2026-w47", "26-W47", "10000-W01", "2026-47", "2026-W47 ", " 2026-W47", "2026-W47\n", "2026-W47junk", "2026-W-1", "２０２６-W47"} {
		t.Run(label, func(t *testing.T) {
			week, err := ParseWeek(label)
			if !errors.Is(err, ErrInvalidWeek) {
				t.Fatalf("error = %v; want ErrInvalidWeek", err)
			}
			if week != (Week{}) {
				t.Errorf("invalid parse exposed a partial week: %+v", week)
			}
		})
	}
}
