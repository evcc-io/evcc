package util

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWaitTicks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		start := time.Now()

		var got []time.Duration
		for range WaitTicks(ctx, time.Minute) {
			got = append(got, time.Since(start))
			if len(got) == 2 {
				cancel()
			}
		}

		// waits first, ends with ctx
		assert.Equal(t, []time.Duration{time.Minute, 2 * time.Minute}, got)
		assert.Equal(t, 2*time.Minute, time.Since(start))
	})
}

func TestNextOccurrences(t *testing.T) {
	everyDay := []int{0, 1, 2, 3, 4, 5, 6}

	for _, tc := range []struct {
		name, zone, now string
		weekdays        []int
		time            string
		days            int
		want            []string // utc
	}{
		{
			"later today", "Europe/Berlin", "2026-01-14 06:00", everyDay, "07:00", 1,
			[]string{"2026-01-14 06:00"},
		},
		{
			"exactly now", "Europe/Berlin", "2026-01-14 07:00", everyDay, "07:00", 1,
			[]string{"2026-01-14 06:00"},
		},
		{
			"passed today", "Europe/Berlin", "2026-01-14 07:01", everyDay, "07:00", 1,
			[]string{"2026-01-15 06:00"},
		},
		{
			// wednesday, next monday and the friday after that are within 7 days of the monday
			"weekday wrap", "Europe/Berlin", "2026-01-14 12:00", []int{1, 5}, "07:00", 7,
			[]string{"2026-01-16 06:00", "2026-01-19 06:00"},
		},
		{
			"only today's weekday, passed", "Europe/Berlin", "2026-01-14 12:00", []int{3}, "07:00", 7,
			[]string{"2026-01-21 06:00"},
		},
		{
			"wall clock kept across daylight saving start", "Europe/Berlin", "2026-03-27 12:00", everyDay, "07:00", 3,
			[]string{"2026-03-28 06:00", "2026-03-29 05:00", "2026-03-30 05:00"},
		},
		{
			// 02:30 is skipped on march 29 and must not stick to 03:30 on the days after
			"skipped time moves forward for that day only", "Europe/Berlin", "2026-03-27 12:00", everyDay, "02:30", 3,
			[]string{"2026-03-28 01:30", "2026-03-29 01:30", "2026-03-30 00:30"},
		},
		{
			"repeated time takes the first pass", "Europe/Berlin", "2026-10-24 12:00", everyDay, "02:30", 2,
			[]string{"2026-10-25 00:30", "2026-10-26 01:30"},
		},
		{
			"repeated time west of utc", "America/Los_Angeles", "2026-10-31 12:00", everyDay, "01:30", 2,
			[]string{"2026-11-01 08:30", "2026-11-02 09:30"},
		},
		{
			"skipped midnight", "America/Santiago", "2026-09-05 12:00", everyDay, "00:00", 2,
			[]string{"2026-09-06 04:00", "2026-09-07 03:00"},
		},
		{
			// december 30 does not exist, the plan of that friday is not moved to saturday
			"skipped date", "Pacific/Apia", "2011-12-28 12:00", everyDay, "07:00", 5,
			[]string{"2011-12-29 17:00", "2011-12-30 17:00", "2011-12-31 17:00", "2012-01-01 17:00"},
		},
		{
			// 23:30 is skipped on march 28 and becomes 00:30, it still is the occurrence of that saturday
			"skipped time before midnight", "America/Godthab", "2026-03-28 12:00", []int{6, 0}, "23:30", 2,
			[]string{"2026-03-29 01:30", "2026-03-30 00:30"},
		},
		{
			"quarter hour offset", "Asia/Kathmandu", "2026-01-14 12:00", []int{4}, "07:00", 1,
			[]string{"2026-01-15 01:15"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.zone)
			require.NoError(t, err)

			now, err := time.ParseInLocation("2006-01-02 15:04", tc.now, loc)
			require.NoError(t, err)

			res, err := NextOccurrences(now, tc.weekdays, tc.time, tc.days)
			require.NoError(t, err)

			var got []string
			for _, ts := range res {
				assert.Equal(t, loc, ts.Location())
				got = append(got, ts.UTC().Format("2006-01-02 15:04"))
			}
			assert.Equal(t, tc.want, got)
		})
	}

	_, err := NextOccurrences(time.Now(), nil, "07:00", 1)
	require.Error(t, err)

	_, err = NextOccurrences(time.Now(), everyDay, "7 am", 1)
	require.Error(t, err)
}

func TestTimezone(t *testing.T) {
	local := time.Local
	t.Cleanup(func() { time.Local = local })

	// system zone: unknown or a loadable name
	if name := Timezone(); name != "" {
		_, err := time.LoadLocation(name)
		require.NoError(t, err)
	}

	var err error
	time.Local, err = time.LoadLocation("America/Santiago")
	require.NoError(t, err)
	assert.Equal(t, "America/Santiago", Timezone())

	// TZ with a file path names the location by that path
	time.Local = time.FixedZone("/usr/share/zoneinfo/Europe/Berlin", 3600)
	assert.Equal(t, "Europe/Berlin", Timezone())

	for link, want := range map[string]string{
		"/usr/share/zoneinfo/Europe/Berlin":           "Europe/Berlin",
		"../usr/share/zoneinfo/Etc/UTC":               "Etc/UTC",
		"/var/db/timezone/zoneinfo/America/New_York":  "America/New_York",
		"/usr/share/zoneinfo/America/Argentina/Salta": "America/Argentina/Salta",
		"/usr/share/zoneinfo/posix/Europe/Berlin":     "Europe/Berlin",
		"/usr/share/zoneinfo/right/Europe/Berlin":     "Europe/Berlin",
		"/etc/localtime":                              "",
		"":                                            "",
	} {
		assert.Equal(t, want, zoneFromPath(link), link)
	}
}
