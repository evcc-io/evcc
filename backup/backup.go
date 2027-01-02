// Package backup creates periodic database backups and stores them in a local folder
package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
)

const (
	filePrefix = "evcc-backup-"
	timeLayout = "2006-01-02--15-04-05"
	runTimeout = 30 * time.Minute
)

// ErrRunning is returned when a backup is requested while another one is in progress
var ErrRunning = errors.New("backup already running")

// fileRe matches backup files created by the service. Manual downloads kept in the
// same folder (evcc-backup-…--HH-MM.db) do not match and are never pruned.
var fileRe = regexp.MustCompile(`^` + filePrefix + `(\d{4}-\d{2}-\d{2}--\d{2}-\d{2}-\d{2})\.db\.gz(\.age)?$`)

// Status is the published state of the backup service
type Status struct {
	Running       bool      `json:"running"`
	LastSuccess   time.Time `json:"lastSuccess,omitzero"`
	LastFile      string    `json:"lastFile,omitempty"`
	LastError     string    `json:"lastError,omitempty"`
	LastErrorTime time.Time `json:"lastErrorTime,omitzero"`
	LastErrorCode string    `json:"lastErrorCode,omitempty"` // see ErrorCode
	Next          time.Time `json:"next,omitzero"`
}

// Service runs scheduled backups
type Service struct {
	log      *util.Logger
	clock    clock.Clock
	conf     Config
	dir      folder
	snapshot func(ctx context.Context, path string) error
	publish  func(Status)
	sleep    func(context.Context, time.Duration) bool // injectable for tests, false if cancelled

	run    sync.Mutex // serializes backup runs
	pub    sync.Mutex // orders status publication
	mu     sync.Mutex // guards status
	status Status
}

// New creates a backup service
func New(conf Config) (*Service, error) {
	if err := conf.Validate(); err != nil {
		return nil, err
	}

	s := &Service{
		log:      util.NewLogger("backup"),
		clock:    clock.New(),
		conf:     conf,
		dir:      folder(conf.Path),
		snapshot: databaseSnapshot,
		publish:  func(Status) {},
	}
	s.sleep = s.sleepCtx

	return s, nil
}

// databaseSnapshot writes a consistent copy of the live database to path
func databaseSnapshot(ctx context.Context, path string) error {
	if err := settings.Persist(); err != nil {
		return fmt.Errorf("persisting settings: %w", err)
	}
	return db.Backup(ctx, path)
}

// sleepCtx waits for the duration and returns false if the context is cancelled first
func (s *Service) sleepCtx(ctx context.Context, d time.Duration) bool {
	t := s.clock.Timer(d)
	defer t.Stop()

	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// Status returns the current status
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *Service) update(fun func(*Status)) {
	// publish in the order of the updates, an older status must never overwrite a newer one
	s.pub.Lock()
	defer s.pub.Unlock()

	s.mu.Lock()
	fun(&s.status)
	status := s.status
	s.mu.Unlock()

	s.publish(status)
}

// Run executes backups according to the schedule until the context is cancelled
// or no next backup time can be determined.
func (s *Service) Run(ctx context.Context) {
	s.loadLastBackup()

	for {
		next := s.conf.Next(s.clock.Now())
		if next.IsZero() {
			s.log.ERROR.Println("no next backup time found, schedule stopped")
			return
		}

		s.update(func(st *Status) { st.Next = next })
		s.log.DEBUG.Printf("next backup at %v", next.Round(time.Second))

		if !s.sleep(ctx, s.clock.Until(next)) {
			return
		}

		// a failed backup is shown in the status, the next scheduled run tries again
		if _, err := s.Backup(ctx); errors.Is(err, ErrRunning) {
			s.log.DEBUG.Println("skipping scheduled backup, manual backup running")
		}
	}
}

// loadLastBackup takes the last successful backup from the folder, the status is not persisted
func (s *Service) loadLastBackup() {
	files, err := listBackups(s.dir)
	if err != nil {
		s.log.WARN.Printf("listing backups: %v", err)
		return
	}

	if len(files) == 0 {
		return
	}

	newest := files[len(files)-1]
	s.update(func(st *Status) {
		if newest.Time.After(st.LastSuccess) {
			st.LastSuccess = newest.Time
			st.LastFile = newest.Name
		}
	})
}

// Backup creates a backup immediately and returns the name of the created file
func (s *Service) Backup(ctx context.Context) (string, error) {
	if !s.run.TryLock() {
		return "", ErrRunning
	}
	defer s.run.Unlock()

	s.update(func(st *Status) { st.Running = true })

	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	start := s.clock.Now()
	name, err := s.backup(ctx, start)

	s.update(func(st *Status) {
		st.Running = false
		if err != nil {
			st.LastError = err.Error()
			st.LastErrorTime = s.clock.Now()
			st.LastErrorCode = ErrorCode(err)
			return
		}
		st.LastError = ""
		st.LastErrorTime = time.Time{}
		st.LastErrorCode = ""
		st.LastSuccess = start
		st.LastFile = name
	})

	if err != nil {
		s.log.ERROR.Printf("backup to %s failed: %v", s.conf.Path, err)
		return "", err
	}

	s.log.INFO.Printf("backup created: %s in %s (%v)", name, s.conf.Path, s.clock.Since(start).Round(time.Millisecond))
	return name, nil
}

func (s *Service) backup(ctx context.Context, ts time.Time) (string, error) {
	dir, err := os.MkdirTemp("", "evcc-backup-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)

	raw := filepath.Join(dir, "evcc.db")
	if err := s.snapshot(ctx, raw); err != nil {
		return "", fmt.Errorf("database snapshot: %w", err)
	}

	in, err := os.Open(raw)
	if err != nil {
		return "", err
	}
	defer in.Close()

	// compress straight into the folder
	name := filePrefix + ts.Format(timeLayout) + Extension
	write := func(w io.Writer) error { return Encode(w, in) }
	if s.conf.Encrypt {
		name += EncryptedExtension
		compress := write
		write = func(w io.Writer) error { return encrypted(w, s.conf.Password, compress) }
	}
	if err := s.dir.put(name, write); err != nil {
		return "", fmt.Errorf("write: %w", err)
	}

	if err := s.prune(); err != nil {
		// the backup itself succeeded, a failed cleanup is retried with the next run
		s.log.WARN.Printf("removing old backups: %v", err)
	}

	return name, nil
}

// file is a backup file created by the service
type file struct {
	Name string
	Time time.Time
}

// listBackups lists the backup files in the folder, oldest first. Unrelated files are ignored.
func listBackups(dir folder) ([]file, error) {
	names, err := dir.list()
	if err != nil {
		return nil, err
	}

	var res []file
	for _, name := range names {
		m := fileRe.FindStringSubmatch(name)
		if m == nil {
			continue
		}

		if ts, err := time.ParseInLocation(timeLayout, m[1], time.Local); err == nil {
			res = append(res, file{Name: name, Time: ts})
		}
	}

	slices.SortFunc(res, func(a, b file) int { return a.Time.Compare(b.Time) })

	return res, nil
}

// prune deletes the oldest backups exceeding the configured number
func (s *Service) prune() error {
	files, err := listBackups(s.dir)
	if err != nil {
		return err
	}

	var errs []error
	for len(files) > s.conf.Keep {
		if err := s.dir.delete(files[0].Name); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", files[0].Name, err))
		} else {
			s.log.DEBUG.Printf("removed old backup: %s", files[0].Name)
		}
		files = files[1:]
	}

	return errors.Join(errs...)
}
