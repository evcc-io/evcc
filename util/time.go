package util

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// WaitTicks waits for the interval before each yield until ctx is done
func WaitTicks(ctx context.Context, interval time.Duration) func(yield func() bool) {
	return func(yield func() bool) {
		for tick := time.Tick(interval); ; {
			select {
			case <-tick:
			case <-ctx.Done():
				return
			}

			// both may be ready
			if ctx.Err() != nil || !yield() {
				return
			}
		}
	}
}

// wallClock returns the time of day on the given date.
// A skipped time moves forward, a repeated one takes the first pass.
func wallClock(year int, month time.Month, day, hour, minute int, loc *time.Location) time.Time {
	// time.Date does not define the result around a transition, so resolve the offset here
	wall := time.Date(year, month, day, hour, minute, 0, 0, time.UTC)

	at := func(offset int) (time.Time, bool) {
		ts := wall.Add(-time.Duration(offset) * time.Second).In(loc)
		_, o := ts.Zone()
		return ts, o == offset
	}

	_, before := wall.Add(-24 * time.Hour).In(loc).Zone()
	_, after := wall.Add(24 * time.Hour).In(loc).Zone()

	first, ok := at(before)
	if ok {
		return first
	}
	if second, ok := at(after); ok {
		return second
	}

	// skipped: the offset before the transition moves it forward
	return first
}

// NextOccurrences returns when the wall clock time (HH:MM) is reached on the given weekdays (0 = Sunday)
// in the time zone of now: the next occurrence and all further ones within the given days from it.
func NextOccurrences(now time.Time, weekdays []int, timeStr string, days int) ([]time.Time, error) {
	parsed, err := time.Parse("15:04", timeStr)
	if err != nil {
		return nil, fmt.Errorf("invalid time format, expected HH:MM: %w", err)
	}

	year, month, day := now.Date()

	// at returns the occurrence in i days, false if that day does not count
	at := func(i int) (time.Time, bool) {
		ts := wallClock(year, month, day+i, parsed.Hour(), parsed.Minute(), now.Location())

		// a date the time zone skips has no occurrence. Checked at noon: a time skipped
		// late in the evening moves into the next day and still belongs to this one
		date := time.Date(year, month, day+i, 0, 0, 0, 0, time.UTC)
		noon := wallClock(year, month, day+i, 12, 0, now.Location())
		return ts, noon.Day() == date.Day() && slices.Contains(weekdays, int(noon.Weekday()))
	}

	// today may have passed and a date may be skipped
	first := -1
	for i := 0; i <= 8 && first < 0; i++ {
		if ts, ok := at(i); ok && !ts.Before(now) {
			first = i
		}
	}

	if first < 0 {
		return nil, errors.New("no valid weekday found")
	}

	var res []time.Time
	for i := first; i < first+days; i++ {
		if ts, ok := at(i); ok {
			res = append(res, ts)
		}
	}

	return res, nil
}

// zoneFromPath returns the IANA name of a zoneinfo file path
func zoneFromPath(path string) string {
	_, name, _ := strings.Cut(path, "zoneinfo/")
	// variants of the same zones that only the system knows by this name
	name = strings.TrimPrefix(name, "posix/")
	return strings.TrimPrefix(name, "right/")
}

// Timezone returns the IANA name of the local time zone, empty if it cannot be determined
func Timezone() string {
	// named if set by TZ or assigned, TZ may also be a file
	if name := time.Local.String(); name != "Local" {
		if strings.HasPrefix(name, "/") {
			return zoneFromPath(name)
		}
		return name
	}

	var names []string
	if link, err := os.Readlink("/etc/localtime"); err == nil {
		names = append(names, zoneFromPath(link))
	}
	if b, err := os.ReadFile("/etc/timezone"); err == nil {
		names = append(names, strings.TrimSpace(string(b)))
	}

	now := time.Now()
	_, offset := now.Zone()

	for _, name := range names {
		if name == "" {
			continue
		}
		// guard against a stale file
		if loc, err := time.LoadLocation(name); err == nil {
			if _, o := now.In(loc).Zone(); o == offset {
				return name
			}
		}
	}

	return ""
}
