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

// Config is the automatic backup configuration. All fields are required, defaults are provided by the UI.
type Config struct {
	Schedule string       `json:"schedule"`          // daily or weekly
	Time     string       `json:"time"`              // local time of day, HH:MM
	Weekday  time.Weekday `json:"weekday,omitempty"` // weekly only, 0 = Sunday
	Keep     int          `json:"keep"`              // number of backups to retain in the folder
	Path     string       `json:"path"`              // absolute path of the backup folder
	Encrypt  bool         `json:"encrypt,omitempty"`
	Password string       `json:"password,omitempty"` // backup password, required to encrypt
}

// Redacted returns the configuration with masked backup password
func (c Config) Redacted() Config {
	c.Password = util.Masked(c.Password)
	return c
}

// Configured reports whether automatic backups are enabled
func (c Config) Configured() bool {
	return c.Path != ""
}

// Validate checks the configuration for consistency
func (c Config) Validate() error {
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

	if c.Keep < 1 {
		return fmt.Errorf("invalid number of backups to keep: %d", c.Keep)
	}

	if c.Encrypt && c.Password == "" {
		return ErrMissingPassword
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

// Next returns the next scheduled backup time strictly after now.
// Daylight saving is handled by util.NextOccurrences.
func (c Config) Next(now time.Time) time.Time {
	// an error leaves no occurrences
	res, _ := util.NextOccurrences(now, c.weekdays(), c.Time, 8)
	for _, ts := range res {
		if ts.After(now) {
			return ts
		}
	}
	return time.Time{}
}
