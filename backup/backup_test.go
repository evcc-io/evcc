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

	"filippo.io/age"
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

func TestNextDaylightSaving(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)

	local := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = local })

	at := func(s string) time.Time {
		ts, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		require.NoError(t, err)
		return ts
	}

	// 2026-03-29 02:30 does not exist, it moves forward to 03:30 CEST
	conf := Config{Schedule: Daily, Time: "02:30"}
	next := conf.Next(at("2026-03-29 01:00"))
	assert.Equal(t, at("2026-03-29 03:30"), next)
	assert.Equal(t, at("2026-03-30 02:30"), conf.Next(next))

	// 2026-10-25 02:30 occurs twice, the first pass counts
	next = conf.Next(at("2026-10-25 01:00"))
	assert.Equal(t, "2026-10-25 02:30 +0200", next.Format("2006-01-02 15:04 -0700"))
}

// testConfig returns a complete daily configuration for the folder
func testConfig(dir string) Config {
	return Config{Schedule: Daily, Time: "03:00", Keep: 7, Path: dir}
}

func TestValidate(t *testing.T) {
	valid := testConfig("/tmp/x")
	assert.NoError(t, valid.Validate())

	with := func(fun func(*Config)) Config {
		c := valid
		fun(&c)
		return c
	}

	assert.Error(t, with(func(c *Config) { c.Time = "25:00" }).Validate())
	assert.Error(t, with(func(c *Config) { c.Time = "" }).Validate(), "time required")
	assert.Error(t, with(func(c *Config) { c.Schedule = "hourly" }).Validate())
	assert.Error(t, with(func(c *Config) { c.Schedule = "" }).Validate(), "schedule required")
	assert.Error(t, with(func(c *Config) { c.Schedule, c.Weekday = Weekly, 7 }).Validate())
	assert.Error(t, with(func(c *Config) { c.Keep = 0 }).Validate(), "keep required")
	assert.ErrorIs(t, with(func(c *Config) { c.Path = "" }).Validate(), ErrMissingPath)
	assert.ErrorIs(t, with(func(c *Config) { c.Path = "backups" }).Validate(), ErrRelativePath)
}

func newTestService(t *testing.T, keep int) (*Service, *clock.Mock, string) {
	t.Helper()

	dir := t.TempDir()
	conf := testConfig(dir)
	conf.Keep = keep
	s, err := New(conf)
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

func TestBackupEncrypted(t *testing.T) {
	s, _, dir := newTestService(t, 1)
	s.conf.Encrypt = true
	s.conf.Password = "secret"

	name, err := s.Backup(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "evcc-backup-2026-11-20--03-00-00.db.gz.age", name)

	f, err := os.Open(filepath.Join(dir, name))
	require.NoError(t, err)
	defer f.Close()
	identity, err := age.NewScryptIdentity("secret")
	require.NoError(t, err)
	dec, err := age.Decrypt(f, identity)
	require.NoError(t, err)
	zr, err := gzip.NewReader(dec)
	require.NoError(t, err)
	b, err := io.ReadAll(zr)
	require.NoError(t, err)
	assert.Equal(t, "sqlite content", string(b))

	// encrypted backups are pruned as well
	s.clock.(*clock.Mock).Add(time.Hour)
	_, err = s.Backup(t.Context())
	require.NoError(t, err)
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

func TestBackupMissingFolder(t *testing.T) {
	s, _, dir := newTestService(t, 3)

	// e.g. a USB stick that is not mounted
	missing := filepath.Join(dir, "usb")
	s.dir = folder(missing)

	_, err := s.Backup(t.Context())
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.Equal(t, CodeNotFound, s.Status().LastErrorCode)

	_, err = os.Stat(missing)
	assert.ErrorIs(t, err, os.ErrNotExist, "folder not created")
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

	// unrelated files and manual downloads are never pruned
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
		"evcc-backup-2026-11-01--10-00.db",
		"evcc-backup-2026-11-21--03-00-00.db.gz",
		"evcc-backup-2026-11-22--03-00-00.db.gz",
		"evcc-backup-2026-11-23--03-00-00.db.gz",
	}, files)
}

func TestStatusFromFolder(t *testing.T) {
	s, _, dir := newTestService(t, 3)

	for _, name := range []string{
		"evcc-backup-2026-11-19--03-00-00.db.gz",
		"evcc-backup-2026-11-20--03-00-00.db.gz",
		"evcc-backup-2026-11-21--10-00.db", // manual download
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o644))
	}

	s.loadLastBackup()
	assert.Equal(t, "evcc-backup-2026-11-20--03-00-00.db.gz", s.Status().LastFile)
	assert.Equal(t, time.Date(2026, 11, 20, 3, 0, 0, 0, time.Local), s.Status().LastSuccess)
}

func TestRun(t *testing.T) {
	s, clk, dir := newTestService(t, 3)
	clk.Set(time.Date(2026, 11, 20, 2, 0, 0, 0, time.Local))

	// the first run fails, the next scheduled run tries again
	var attempts int
	s.snapshot = func(_ context.Context, path string) error {
		if attempts++; attempts == 1 {
			return assert.AnError
		}
		return os.WriteFile(path, []byte("sqlite content"), 0o644)
	}

	sleeps := make(chan time.Duration)
	resume := make(chan struct{})
	s.sleep = func(_ context.Context, d time.Duration) bool {
		sleeps <- d
		<-resume
		return true
	}

	go s.Run(t.Context())

	// wait until the schedule sleeps, then let it run the backup
	step := func(exp time.Duration) {
		t.Helper()
		require.Equal(t, exp, <-sleeps)
		clk.Add(exp)
		resume <- struct{}{}
	}

	step(time.Hour)
	step(24 * time.Hour) // first backup failed

	// the next scheduled backup has run once the schedule sleeps again
	assert.Equal(t, 24*time.Hour, <-sleeps)
	assert.Equal(t, time.Date(2026, 11, 22, 3, 0, 0, 0, time.Local), s.Status().Next)
	assert.Empty(t, s.Status().LastError, "error cleared by the next run")

	files, err := listBackups(folder(dir))
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Equal(t, "evcc-backup-2026-11-21--03-00-00.db.gz", files[0].Name)
}

func TestRunWithoutNext(t *testing.T) {
	s, _, _ := newTestService(t, 3)
	s.conf.Time = "invalid"

	done := make(chan struct{})
	go func() {
		s.Run(t.Context())
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("schedule must stop without next backup time")
	}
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

	files, err := listBackups(folder(dir))
	require.NoError(t, err)
	require.Len(t, files, 2, "pruned to keep")

	src, err := os.Open(filepath.Join(dir, files[1].Name))
	require.NoError(t, err)
	defer src.Close()

	db := filepath.Join(t.TempDir(), "restored.db")
	require.NoError(t, Decode(src, db))
	b, err := os.ReadFile(db)
	require.NoError(t, err)
	assert.Equal(t, "SQLite format 3\x00day 3", string(b))
}

func TestRunCancel(t *testing.T) {
	s, _, dir := newTestService(t, 3)
	s.clock = clock.New()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()

	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("schedule must stop when cancelled")
	}

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "no backup when cancelled")
}
