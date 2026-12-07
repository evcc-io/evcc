package backup

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type published struct {
	mu   sync.Mutex
	conf []Config
}

func (p *published) add(conf Config, _ Status) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.conf = append(p.conf, conf)
}

func (p *published) last() Config {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.conf[len(p.conf)-1]
}

func TestManagerApply(t *testing.T) {
	var pub published
	m := NewManager(pub.add)
	t.Cleanup(func() { _ = m.Apply(Config{}) })
	m.setup = func(s *Service) {
		s.snapshot = func(_ context.Context, path string) error {
			return os.WriteFile(path, []byte("sqlite content"), 0o644)
		}
	}

	_, err := m.Backup(t.Context())
	require.ErrorIs(t, err, ErrNotConfigured)

	first, second := testConfig(t.TempDir()), testConfig(t.TempDir())
	require.NoError(t, m.Apply(first))
	require.NoError(t, m.Apply(second), "applied without restart")
	assert.Equal(t, second, m.Config())
	assert.Equal(t, second, pub.last())

	// the backup goes to the new folder only
	_, err = m.Backup(t.Context())
	require.NoError(t, err)

	files, err := listBackups(folder(second.Path))
	require.NoError(t, err)
	assert.Len(t, files, 1)

	files, err = listBackups(folder(first.Path))
	require.NoError(t, err)
	assert.Empty(t, files)
	assert.Equal(t, second, pub.last(), "replaced service does not publish")

	// disable
	require.NoError(t, m.Apply(Config{}))
	assert.Equal(t, Config{}, pub.last())
	_, err = m.Backup(t.Context())
	assert.ErrorIs(t, err, ErrNotConfigured)
}

func TestManagerInvalid(t *testing.T) {
	var pub published
	m := NewManager(pub.add)

	conf := testConfig("backups")
	assert.ErrorIs(t, m.Apply(conf), ErrRelativePath)
	assert.Equal(t, conf, pub.last(), "invalid configuration is published with error")

	_, err := m.Backup(t.Context())
	assert.ErrorIs(t, err, ErrNotConfigured)
}
