package backup

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/evcc-io/evcc/util"
)

// Schedule frequencies
const (
	Daily  = "daily"
	Weekly = "weekly"
)

const defaultKeep = 7

// Config is the automatic backup configuration
type Config struct {
	Schedule string       `json:"schedule"`          // daily or weekly
	Time     string       `json:"time"`              // local time of day, HH:MM
	Weekday  time.Weekday `json:"weekday,omitempty"` // weekly only, 0 = Sunday
	Keep     int          `json:"keep"`              // number of backups to retain in the folder
	Path     string       `json:"path"`              // absolute path of the backup folder
}

// Configured reports whether automatic backups are enabled
func (c Config) Configured() bool {
	return c.Path != ""
}

// WithDefaults returns the config with defaults applied, i.e. the configuration the service runs with
func (c Config) WithDefaults() Config {
	if c.Schedule == "" {
		c.Schedule = Daily
	}
	if c.Time == "" {
		c.Time = "03:00"
	}
	if c.Keep <= 0 {
		c.Keep = defaultKeep
	}
	return c
}

// Validate checks the configuration for consistency
func (c Config) Validate() error {
	c = c.WithDefaults()

	if _, err := time.Parse("15:04", c.Time); err != nil {
		return fmt.Errorf("invalid time %q, expected HH:MM", c.Time)
	}

	switch c.Schedule {
	case Daily:
	case Weekly:
		if c.Weekday < time.Sunday || c.Weekday > time.Saturday {
			return fmt.Errorf("invalid weekday: %d", c.Weekday)
		}
	default:
		return fmt.Errorf("invalid schedule: %s", c.Schedule)
	}

	return validatePath(c.Path)
}

// validatePath checks the backup folder path
func validatePath(path string) error {
	if path == "" {
		return ErrMissingPath
	}
	// relative paths depend on the working directory, e.g. "evcc" is the binary itself
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%w: %q", ErrRelativePath, path)
	}
	return nil
}

// weekdays returns the weekdays with a scheduled backup
func (c Config) weekdays() []int {
	if c.Schedule == Weekly {
		return []int{int(c.Weekday)}
	}
	return []int{0, 1, 2, 3, 4, 5, 6}
}

// occurrences returns the scheduled backup times from the first one at or after from,
// within the given number of days. Daylight saving is handled by util.NextOccurrences.
func (c Config) occurrences(from time.Time, days int) []time.Time {
	res, err := util.NextOccurrences(from, c.weekdays(), c.Time, days)
	if err != nil {
		return nil
	}
	return res
}

// Next returns the next scheduled backup time strictly after now
func (c Config) Next(now time.Time) time.Time {
	for _, ts := range c.occurrences(now, 8) {
		if ts.After(now) {
			return ts
		}
	}
	return time.Time{}
}

// Prev returns the latest scheduled backup time at or before now
func (c Config) Prev(now time.Time) time.Time {
	var prev time.Time
	// search from more than a week back, the first match is at most one period before now
	for _, ts := range c.occurrences(now.AddDate(0, 0, -8), 9) {
		if ts.After(now) {
			break
		}
		prev = ts
	}
	return prev
}
