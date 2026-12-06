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
	filePrefix  = "evcc-backup-"
	timeLayout  = "2006-01-02--15-04-05"
	runTimeout  = 30 * time.Minute
	catchUpWait = 2 * time.Minute // let the system settle after startup before catching up
)

// EventFailed is the notification event raised when a scheduled backup failed after all retries.
// The event attribute backupError contains the error message, backupReason a translated explanation.
const EventFailed = "backupfailed"

// ErrRunning is returned when a backup is requested while another one is in progress
var ErrRunning = errors.New("backup already running")

// fileRe matches backup files created by evcc, both automatic ones and manual downloads
var fileRe = regexp.MustCompile(`^` + filePrefix + `(\d{4}-\d{2}-\d{2}--\d{2}-\d{2}(?:-\d{2})?)\.db(?:\.gz)?$`)

// Status is the published state of the backup service
type Status struct {
	Running       bool      `json:"running"`
	LastSuccess   time.Time `json:"lastSuccess,omitzero"`
	LastFile      string    `json:"lastFile,omitempty"`
	LastError     string    `json:"lastError,omitempty"`
	LastErrorTime time.Time `json:"lastErrorTime,omitzero"`
	LastErrorCode string    `json:"lastErrorCode,omitempty"` // see ErrorCode
	Next          time.Time `json:"next,omitzero"`
	Retry         bool      `json:"retry,omitempty"` // next is a retry of a failed backup
}

// Service runs scheduled backups
type Service struct {
	log      *util.Logger
	clock    clock.Clock
	conf     Config
	dir      folder
	snapshot func(ctx context.Context, path string) error
	publish  func(Status)
	notify   func(error)         // called when a scheduled backup finally failed
	sleep    func(time.Duration) // injectable for tests
	onWait   func()              // called before waiting for a running backup, for tests

	run    sync.Mutex // serializes backup runs
	pub    sync.Mutex // orders status publication
	mu     sync.Mutex // guards status
	status Status
}

// New creates a backup service. The publish callback receives every status change.
func New(conf Config, publish func(Status)) (*Service, error) {
	conf = conf.WithDefaults()
	if err := conf.Validate(); err != nil {
		return nil, err
	}

	if publish == nil {
		publish = func(Status) {}
	}

	s := &Service{
		log:      util.NewLogger("backup"),
		clock:    clock.New(),
		notify:   func(error) {},
		conf:     conf,
		dir:      folder(conf.Path),
		snapshot: databaseSnapshot,
		publish:  publish,
	}
	s.sleep = func(d time.Duration) { s.clock.Sleep(d) }

	return s, nil
}

// OnFailure registers a callback for scheduled backups that failed after all retries
func (s *Service) OnFailure(fun func(error)) {
	s.notify = fun
}

// databaseSnapshot writes a consistent copy of the live database to path
func databaseSnapshot(ctx context.Context, path string) error {
	if err := settings.Persist(); err != nil {
		return fmt.Errorf("persisting settings: %w", err)
	}
	return db.Backup(ctx, path)
}

// Uses reports whether the service runs with the given configuration
func (s *Service) Uses(conf Config) bool {
	return s.conf == conf.WithDefaults()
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

// Run executes backups according to the schedule. It does not return.
func (s *Service) Run() {
	if s.overdue() {
		s.log.INFO.Printf("last backup is overdue, catching up in %v", catchUpWait)
		s.update(func(st *Status) { st.Next, st.Retry = s.clock.Now().Add(catchUpWait), false })
		s.sleep(catchUpWait)

		// a manual backup may have been created in the meantime
		if s.overdue() {
			s.scheduled()
		}
	}

	for {
		next := s.conf.Next(s.clock.Now())
		s.update(func(st *Status) { st.Next, st.Retry = next, false })
		s.log.DEBUG.Printf("next backup at %v", next.Round(time.Second))

		s.sleep(s.clock.Until(next))
		s.scheduled()
	}
}

// retryDelays are the waits before retrying a failed scheduled backup, e.g. while a network drive is unavailable
var retryDelays = []time.Duration{15 * time.Minute, time.Hour, 4 * time.Hour}

// scheduled runs a scheduled backup and retries on failure. Retries never reach into the next
// scheduled run. If the backup still fails, the failure callback is invoked once.
func (s *Service) scheduled() {
	started := s.clock.Now()

	for attempt := 0; ; {
		prev := s.Status().LastSuccess

		_, err := s.Backup(context.Background())
		if errors.Is(err, ErrRunning) {
			// a manual backup is in progress, it replaces this run only if it succeeds
			s.waitRunning()
			if !s.Status().LastSuccess.Equal(prev) {
				return
			}
			continue
		}
		if err == nil {
			return
		}

		if attempt == len(retryDelays) {
			s.notify(err)
			return
		}

		// the delay counts from the failure, a slow attempt must not shorten it
		retry := s.clock.Now().Add(retryDelays[attempt])
		if !retry.Before(s.conf.Next(started)) {
			s.notify(err)
			return
		}
		attempt++

		s.log.INFO.Printf("retrying backup at %v (%d/%d)", retry.Round(time.Second), attempt, len(retryDelays))
		s.update(func(st *Status) { st.Next, st.Retry = retry, true })
		s.sleep(s.clock.Until(retry))

		// a manual backup may have succeeded in the meantime
		if s.Status().LastSuccess.After(started) {
			return
		}
	}
}

// waitRunning waits until a running backup has finished
func (s *Service) waitRunning() {
	if s.onWait != nil {
		s.onWait()
	}
	s.run.Lock()
	defer s.run.Unlock()
}

// overdue checks whether a scheduled backup was missed, e.g. because evcc was not running at
// the scheduled time. A folder that cannot be listed counts as overdue, the catch-up then
// retries until the folder is available again.
func (s *Service) overdue() bool {
	files, err := listBackups(s.dir)
	if err != nil {
		s.log.WARN.Printf("listing backups: %v", err)
		return true
	}

	if len(files) == 0 {
		return true
	}

	// the status is not persisted, the newest file tells when the last backup happened
	newest := files[len(files)-1]
	s.update(func(st *Status) {
		if newest.Time.After(st.LastSuccess) {
			st.LastSuccess = newest.Time
			st.LastFile = newest.Name
		}
	})

	// file names have a resolution of one second
	return newest.Time.Before(s.conf.Prev(s.clock.Now()).Truncate(time.Second))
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

	name, err := s.uniqueName(ts)
	if err != nil {
		return "", err
	}

	out := filepath.Join(dir, name)
	if err := Encode(raw, out); err != nil {
		return "", fmt.Errorf("encoding: %w", err)
	}

	f, err := os.Open(out)
	if err != nil {
		return "", err
	}
	defer f.Close()

	if err := s.dir.put(name, ctxReader{ctx, f}); err != nil {
		return "", fmt.Errorf("write: %w", err)
	}

	if err := s.prune(); err != nil {
		// the backup itself succeeded, a failed cleanup is retried with the next run
		s.log.WARN.Printf("removing old backups: %v", err)
	}

	return name, nil
}

// uniqueName returns the file name for a backup started at ts. Runs are serialized,
// a run within the same second as an existing backup gets the next free second.
func (s *Service) uniqueName(ts time.Time) (string, error) {
	files, err := listBackups(s.dir)
	if err != nil {
		return "", err
	}

	for {
		name := filePrefix + ts.Format(timeLayout) + Extension
		if !slices.ContainsFunc(files, func(f File) bool { return f.Name == name }) {
			return name, nil
		}
		ts = ts.Add(time.Second)
	}
}

// ctxReader stops reading once the context is done, e.g. after the backup timeout
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// File is a backup file stored in the backup folder
type File struct {
	Name string    `json:"name"`
	Time time.Time `json:"time"`
}

// parseFile returns the backup file for name, ok is false for files not created by evcc
func parseFile(name string) (File, bool) {
	m := fileRe.FindStringSubmatch(name)
	if m == nil {
		return File{}, false
	}

	layout := timeLayout
	if len(m[1]) < len(timeLayout) {
		layout = "2006-01-02--15-04" // manual downloads have no seconds
	}

	ts, err := time.ParseInLocation(layout, m[1], time.Local)
	if err != nil {
		return File{}, false
	}

	return File{Name: name, Time: ts}, true
}

// listBackups lists the backup files in the folder, oldest first. Unrelated files are ignored.
func listBackups(dir folder) ([]File, error) {
	names, err := dir.list()
	if err != nil {
		return nil, err
	}

	var res []File
	for _, name := range names {
		if f, ok := parseFile(name); ok {
			res = append(res, f)
		}
	}

	slices.SortFunc(res, func(a, b File) int { return a.Time.Compare(b.Time) })

	return res, nil
}

// Files lists the backups stored in the folder, newest first
func Files(path string) ([]File, error) {
	if err := validatePath(path); err != nil {
		return nil, err
	}

	res, err := listBackups(folder(path))
	slices.Reverse(res)

	return res, err
}

// ErrNotFound is returned when the requested backup does not exist in the folder
var ErrNotFound = errors.New("backup not found")

// Open opens the backup file name in the folder for reading.
// Only backups created by evcc can be opened. An open file stays readable
// even if it is pruned in the meantime.
func Open(path, name string) (*os.File, error) {
	if _, ok := parseFile(name); !ok {
		return nil, ErrNotFound
	}

	if err := validatePath(path); err != nil {
		return nil, err
	}

	files, err := listBackups(folder(path))
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(files, func(f File) bool { return f.Name == name }) {
		return nil, ErrNotFound
	}

	f, err := os.Open(folder(path).path(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return f, err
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
