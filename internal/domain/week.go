package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"time"
)

var isoWeekPattern = regexp.MustCompile(`^([0-9]{4})-W([0-9]{2})$`)

// Week uses a half-open range: Monday 00:00 UTC through the next Monday.
// This includes all of Sunday without relying on timestamp precision.
type Week struct {
	Label string
	Start time.Time
	End   time.Time
}

func ParseWeek(label string) (Week, error) {
	parts := isoWeekPattern.FindStringSubmatch(label)
	if parts == nil {
		return Week{}, fmt.Errorf("%w: expected YYYY-Www", ErrInvalidWeek)
	}
	year, _ := strconv.Atoi(parts[1])
	week, _ := strconv.Atoi(parts[2])
	if year < 1 || week < 1 || week > 53 {
		return Week{}, fmt.Errorf("%w: year or week out of range", ErrInvalidWeek)
	}

	// ISO week one is the week containing January 4, regardless of which
	// calendar year contains that week's Monday.
	jan4 := time.Date(year, time.January, 4, 0, 0, 0, 0, time.UTC)
	offset := (int(jan4.Weekday()) + 6) % 7
	start := jan4.AddDate(0, 0, -offset+(week-1)*7)
	actualYear, actualWeek := start.ISOWeek()
	if actualYear != year || actualWeek != week {
		return Week{}, fmt.Errorf("%w: week does not exist in the requested ISO year", ErrInvalidWeek)
	}
	return Week{Label: label, Start: start, End: start.AddDate(0, 0, 7)}, nil
}
