package backup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/evcc-io/evcc/server/assets"
	"github.com/evcc-io/evcc/util/locale"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorCode(t *testing.T) {
	assert.Equal(t, CodeConfig, ErrorCode(Check("")))
	assert.Equal(t, CodeConfig, ErrorCode(Check("evcc")))
	assert.Equal(t, CodeNotFound, ErrorCode(fmt.Errorf("write: %w", fs.ErrNotExist)))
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
	assert.Equal(t, CodeAccessDenied, ErrorCode(Check(filepath.Join(dir, "sub"))))
}

func TestReason(t *testing.T) {
	assets.I18n = os.DirFS("../i18n")
	require.NoError(t, locale.Init())

	prev := locale.Localizer
	locale.Localizer = i18n.NewLocalizer(locale.Bundle, "de")
	t.Cleanup(func() { locale.Localizer = prev })

	denied := fmt.Errorf("write: %w", fs.ErrPermission)
	assert.NotEqual(t, denied.Error(), Reason(denied), "translated")

	assert.Equal(t, "something else", Reason(errors.New("something else")), "unknown errors unchanged")
}
