package backup

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrNotConfigured is returned when a backup is requested without configuration
var ErrNotConfigured = errors.New("automatic backup not configured")

// Manager runs the backup service for the current configuration and replaces it
// when the configuration changes, no restart required
type Manager struct {
	mu      sync.Mutex // serializes configuration changes
	conf    Config
	svc     *Service
	cancel  context.CancelFunc
	done    chan struct{} // closed when the running service has stopped
	publish func(Config, Status)
	setup   func(*Service) // injectable for tests

	pub     sync.Mutex // orders publication, a replaced service must not publish anymore
	current *Service
}

// NewManager creates a manager without configuration. The publish callback receives the
// configuration together with every status change.
func NewManager(publish func(Config, Status)) *Manager {
	if publish == nil {
		publish = func(Config, Status) {}
	}
	return &Manager{publish: publish}
}

// Apply stops the running service and starts one with the given configuration.
// An unconfigured configuration disables automatic backups. An invalid configuration
// is published as error status.
func (m *Manager) Apply(conf Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.stop()

	m.conf = conf
	m.svc = nil

	if !conf.Configured() {
		m.activate(nil, Status{})
		return nil
	}

	svc, err := New(conf, nil)
	if err != nil {
		m.fail(err)
		return err
	}

	if m.setup != nil {
		m.setup(svc)
	}

	svc.publish = func(st Status) {
		m.pub.Lock()
		defer m.pub.Unlock()

		if m.current == svc {
			m.publish(conf, st)
		}
	}

	m.svc = svc
	m.activate(svc, svc.Status())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.cancel, m.done = cancel, done

	go func() {
		defer close(done)
		svc.Run(ctx)
	}()

	return nil
}

// stop cancels the running service and waits until it has stopped
func (m *Manager) stop() {
	if m.cancel == nil {
		return
	}

	m.cancel()
	<-m.done
	m.cancel, m.done = nil, nil
}

// activate makes svc the publishing service and publishes its status
func (m *Manager) activate(svc *Service, st Status) {
	m.pub.Lock()
	defer m.pub.Unlock()

	m.current = svc
	m.publish(m.conf, st)
}

// Fail stops automatic backups and publishes the error that prevents them, e.g. an invalid stored configuration
func (m *Manager) Fail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.stop()
	m.svc = nil

	m.fail(err)
}

func (m *Manager) fail(err error) {
	m.pub.Lock()
	defer m.pub.Unlock()

	m.current = nil
	m.publish(m.conf, Status{LastError: err.Error(), LastErrorTime: time.Now(), LastErrorCode: ErrorCode(err)})
}

// Config returns the current configuration
func (m *Manager) Config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.conf
}

// Backup creates a backup immediately and returns the name of the created file
func (m *Manager) Backup(ctx context.Context) (string, error) {
	m.mu.Lock()
	svc := m.svc
	m.mu.Unlock()

	if svc == nil {
		return "", ErrNotConfigured
	}

	return svc.Backup(ctx)
}
