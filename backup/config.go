package backup

import (
	"fmt"
	"path/filepath"
	"time"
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

// withDefaults returns the config with defaults applied
func (c Config) withDefaults() Config {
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
	c = c.withDefaults()

	if _, _, err := c.timeOfDay(); err != nil {
		return err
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

func (c Config) timeOfDay() (int, int, error) {
	t, err := time.Parse("15:04", c.Time)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid time %q, expected HH:MM", c.Time)
	}
	return t.Hour(), t.Minute(), nil
}

// period is the nominal interval between two backups
func (c Config) period() time.Duration {
	if c.Schedule == Weekly {
		return 7 * 24 * time.Hour
	}
	return 24 * time.Hour
}

// Next returns the next scheduled backup time strictly after now
func (c Config) Next(now time.Time) time.Time {
	hour, minute, _ := c.timeOfDay()

	next := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())

	if c.Schedule == Weekly {
		next = next.AddDate(0, 0, (int(c.Weekday)-int(next.Weekday())+7)%7)
		if !next.After(now) {
			next = next.AddDate(0, 0, 7)
		}
		return next
	}

	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}
