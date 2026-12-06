package backup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorCode(t *testing.T) {
	assert.Equal(t, CodeConfig, ErrorCode(Check("")))
	assert.Equal(t, CodeConfig, ErrorCode(Check("evcc")))
	assert.Equal(t, CodeNotFound, ErrorCode(Check(filepath.Join(t.TempDir(), "missing"))))
	assert.Equal(t, CodeNotFound, ErrorCode(fmt.Errorf("write: %w", fs.ErrNotExist)))
	assert.Equal(t, CodeRestartRequired, ErrorCode(ErrRestartRequired))
	assert.Equal(t, CodeInvalidBackup, ErrorCode(fmt.Errorf("%w: corrupt", ErrInvalidBackup)))
	assert.Empty(t, ErrorCode(nil))
	assert.Empty(t, ErrorCode(errors.New("something else")))
}

func TestErrorCodeAccessDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}

	dir := filepath.Join(t.TempDir(), "readonly")
	require.NoError(t, os.Mkdir(dir, 0o555))

	assert.Equal(t, CodeAccessDenied, ErrorCode(Check(dir)))
}
