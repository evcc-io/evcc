package backup

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNext(t *testing.T) {
	loc := time.Local
	at := func(s string) time.Time {
		ts, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		require.NoError(t, err)
		return ts
	}

	// 2026-11-20 is a Friday
	for _, tc := range []struct {
		conf     Config
		now, exp string
	}{
		{Config{Schedule: Daily, Time: "03:00"}, "2026-11-20 02:59", "2026-11-20 03:00"},
		{Config{Schedule: Daily, Time: "03:00"}, "2026-11-20 03:00", "2026-11-21 03:00"},
		{Config{Schedule: Daily, Time: "03:00"}, "2026-11-20 14:00", "2026-11-21 03:00"},
		{Config{Schedule: Daily, Time: "23:30"}, "2026-12-31 23:45", "2027-01-01 23:30"},
		{Config{Schedule: Weekly, Time: "03:00", Weekday: time.Sunday}, "2026-11-20 14:00", "2026-11-22 03:00"},
		{Config{Schedule: Weekly, Time: "03:00", Weekday: time.Friday}, "2026-11-20 02:00", "2026-11-20 03:00"},
		{Config{Schedule: Weekly, Time: "03:00", Weekday: time.Friday}, "2026-11-20 03:00", "2026-11-27 03:00"},
		{Config{Schedule: Weekly, Time: "03:00", Weekday: time.Thursday}, "2026-11-20 14:00", "2026-11-26 03:00"},
	} {
		assert.Equal(t, at(tc.exp), tc.conf.Next(at(tc.now)), "%+v at %s", tc.conf, tc.now)
	}
}

func TestValidate(t *testing.T) {
	const dir = "/tmp/x"

	assert.NoError(t, Config{Path: dir}.Validate(), "defaults")
	assert.Error(t, Config{Path: dir, Time: "25:00"}.Validate())
	assert.Error(t, Config{Path: dir, Schedule: "hourly"}.Validate())
	assert.Error(t, Config{Path: dir, Schedule: Weekly, Weekday: 7}.Validate())
	assert.ErrorIs(t, Config{}.Validate(), ErrMissingPath)
	assert.ErrorIs(t, Config{Path: "backups"}.Validate(), ErrRelativePath)
}

func newTestService(t *testing.T, keep int) (*Service, *clock.Mock, string) {
	t.Helper()

	dir := t.TempDir()
	s, err := New(Config{Keep: keep, Path: dir}, nil)
	require.NoError(t, err)

	clk := clock.NewMock()
	clk.Set(time.Date(2026, 11, 20, 3, 0, 0, 0, time.Local))
	s.clock = clk

	s.snapshot = func(_ context.Context, path string) error {
		return os.WriteFile(path, []byte("sqlite content"), 0o644)
	}

	return s, clk, dir
}

func TestBackup(t *testing.T) {
	s, _, dir := newTestService(t, 3)

	var published []Status
	s.publish = func(st Status) { published = append(published, st) }

	name, err := s.Backup(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "evcc-backup-2026-11-20--03-00-00.db.gz", name)

	// content is the gzipped snapshot
	f, err := os.Open(filepath.Join(dir, name))
	require.NoError(t, err)
	defer f.Close()
	zr, err := gzip.NewReader(f)
	require.NoError(t, err)
	b, err := io.ReadAll(zr)
	require.NoError(t, err)
	assert.Equal(t, "sqlite content", string(b))

	// status: running, then done
	require.Len(t, published, 2)
	assert.True(t, published[0].Running)
	assert.False(t, published[1].Running)
	assert.Equal(t, name, s.Status().LastFile)
	assert.Empty(t, s.Status().LastError)

	// no temp files left behind
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}

func TestBackupError(t *testing.T) {
	s, _, _ := newTestService(t, 3)
	s.snapshot = func(context.Context, string) error { return assert.AnError }

	_, err := s.Backup(t.Context())
	require.ErrorIs(t, err, assert.AnError)
	assert.Contains(t, s.Status().LastError, assert.AnError.Error())
	assert.True(t, s.Status().LastSuccess.IsZero())
}

func TestBackupRunning(t *testing.T) {
	s, _, _ := newTestService(t, 3)

	s.run.Lock()
	defer s.run.Unlock()

	_, err := s.Backup(t.Context())
	assert.ErrorIs(t, err, ErrRunning)
}

func TestPrune(t *testing.T) {
	s, clk, dir := newTestService(t, 3)

	// unrelated files and a manual download must survive, the manual download counts as backup
	for _, name := range []string{"notes.txt", "evcc-backup-2026-11-01--10-00.db", "evcc.db"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o644))
	}

	for range 4 {
		_, err := s.Backup(t.Context())
		require.NoError(t, err)
		clk.Add(24 * time.Hour)
	}

	files, err := s.dir.list()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{
		"notes.txt",
		"evcc.db",
		"evcc-backup-2026-11-21--03-00-00.db.gz",
		"evcc-backup-2026-11-22--03-00-00.db.gz",
		"evcc-backup-2026-11-23--03-00-00.db.gz",
	}, files)
}

func TestOverdue(t *testing.T) {
	s, clk, _ := newTestService(t, 3)

	assert.True(t, s.overdue(), "no backup yet")

	_, err := s.Backup(t.Context())
	require.NoError(t, err)
	assert.False(t, s.overdue())

	clk.Add(25 * time.Hour)
	assert.False(t, s.overdue(), "within grace period")

	clk.Add(time.Hour)
	assert.True(t, s.overdue())
}

func TestStatusFromFolder(t *testing.T) {
	s, _, dir := newTestService(t, 3)

	name := "evcc-backup-2026-11-19--03-00-00.db.gz"
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o644))

	assert.False(t, s.overdue())
	assert.Equal(t, name, s.Status().LastFile)
	assert.Equal(t, time.Date(2026, 11, 19, 3, 0, 0, 0, time.Local), s.Status().LastSuccess)
}

// retryService returns a service whose snapshot fails for the given number of attempts
func retryService(t *testing.T, failures int) (*Service, *[]time.Duration, *[]error) {
	t.Helper()

	s, clk, _ := newTestService(t, 3)

	var attempts int
	s.snapshot = func(_ context.Context, path string) error {
		if attempts++; attempts <= failures {
			return assert.AnError
		}
		return os.WriteFile(path, []byte("sqlite content"), 0o644)
	}

	var sleeps []time.Duration
	s.sleep = func(d time.Duration) {
		sleeps = append(sleeps, d)
		clk.Add(d)
	}

	var notified []error
	s.OnFailure(func(err error) { notified = append(notified, err) })

	return s, &sleeps, &notified
}

func TestRetryFailing(t *testing.T) {
	s, sleeps, notified := retryService(t, 100)

	s.scheduled()

	assert.Equal(t, retryDelays, *sleeps, "all retries")
	assert.True(t, s.Status().Retry)
	require.Len(t, *notified, 1, "notified once")
	assert.ErrorIs(t, (*notified)[0], assert.AnError)
	assert.NotEmpty(t, s.Status().LastError)
}

func TestRetrySucceeds(t *testing.T) {
	s, sleeps, notified := retryService(t, 1)

	s.scheduled()

	assert.Equal(t, retryDelays[:1], *sleeps)
	assert.Empty(t, *notified)
	assert.Empty(t, s.Status().LastError, "error cleared by success")
	assert.True(t, s.Status().Retry, "next was a retry")
	assert.False(t, s.Status().LastSuccess.IsZero())
}

func TestRetryBeforeNextSchedule(t *testing.T) {
	s, sleeps, notified := retryService(t, 100)

	// next scheduled run at 03:30, test clock starts at 03:00
	s.conf.Time = "03:30"

	s.scheduled()

	assert.Equal(t, retryDelays[:1], *sleeps, "1h retry would pass the next run")
	assert.Len(t, *notified, 1)
}

func TestRetryStopsAfterManualBackup(t *testing.T) {
	s, sleeps, notified := retryService(t, 100)

	inner := s.sleep
	s.sleep = func(d time.Duration) {
		inner(d)
		// user clicked "back up now" while waiting
		s.update(func(st *Status) { st.LastSuccess = s.clock.Now() })
	}

	s.scheduled()

	assert.Len(t, *sleeps, 1)
	assert.Empty(t, *notified)
}

func TestFilesAndLookup(t *testing.T) {
	dir := t.TempDir()

	for name, content := range map[string]string{
		"evcc-backup-2026-11-20--03-00-00.db.gz":     "old",
		"evcc-backup-2026-11-22--03-00-00.db.gz":     "new",
		"evcc-backup-2026-11-21--10-15.db.gz":        "manual",
		"evcc-backup-2026-11-23--03-00-00.db.gz.age": "encrypted, not supported",
		"notes.txt": "unrelated",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}

	files, err := Files(dir)
	require.NoError(t, err)
	require.Len(t, files, 3, "unrelated files ignored")

	assert.Equal(t, "evcc-backup-2026-11-22--03-00-00.db.gz", files[0].Name, "newest first")
	assert.Equal(t, time.Date(2026, 11, 22, 3, 0, 0, 0, time.Local), files[0].Time)
	assert.Equal(t, "evcc-backup-2026-11-21--10-15.db.gz", files[1].Name)
	assert.Equal(t, "evcc-backup-2026-11-20--03-00-00.db.gz", files[2].Name)

	path, err := Lookup(dir, files[0].Name)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, files[0].Name), path)

	for _, name := range []string{
		"notes.txt",                                  // not a backup
		"evcc-backup-2026-11-24--03-00-00.db.gz",     // does not exist
		"../evcc-backup-2026-11-22--03-00-00.db.gz",  // no path components
		"sub/evcc-backup-2026-11-22--03-00-00.db.gz", // no path components
	} {
		_, err := Lookup(dir, name)
		assert.ErrorIs(t, err, ErrNotFound, name)
	}

	// empty folder
	files, err = Files(filepath.Join(dir, "missing"))
	require.NoError(t, err)
	assert.Empty(t, files)
}

// TestRoundTrip creates backups like the scheduler does, prunes old ones and restores the newest
func TestRoundTrip(t *testing.T) {
	s, clk, dir := newTestService(t, 2)

	var day int
	s.snapshot = func(_ context.Context, path string) error {
		return os.WriteFile(path, fmt.Appendf(nil, "SQLite format 3\x00day %d", day), 0o600)
	}

	for day = 1; day <= 3; day++ {
		_, err := s.Backup(t.Context())
		require.NoError(t, err, "backup day %d", day)
		clk.Add(24 * time.Hour)
	}

	files, err := Files(dir)
	require.NoError(t, err)
	require.Len(t, files, 2, "pruned to keep")

	src, err := Lookup(dir, files[0].Name)
	require.NoError(t, err)

	db := filepath.Join(t.TempDir(), "restored.db")
	require.NoError(t, Decode(src, db))
	b, err := os.ReadFile(db)
	require.NoError(t, err)
	assert.Equal(t, "SQLite format 3\x00day 3", string(b))
}

func TestUses(t *testing.T) {
	conf := Config{Path: t.TempDir()}
	s, err := New(conf, nil)
	require.NoError(t, err)

	assert.True(t, s.Uses(conf), "defaults applied")

	changed := conf
	changed.Path = t.TempDir()
	assert.False(t, s.Uses(changed), "folder changed")

	changed = conf
	changed.Keep = 3
	assert.False(t, s.Uses(changed), "retention changed")
}
