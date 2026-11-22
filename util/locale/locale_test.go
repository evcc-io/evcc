package locale

import (
	"os"
	"testing"

	"github.com/evcc-io/evcc/server/assets"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocales(t *testing.T) {
	assets.I18n = os.DirFS("../../i18n")
	require.NoError(t, Init())
	assert.Less(t, 1, len(Bundle.LanguageTags()))

	// backup error explanations are used in notifications
	de := i18n.NewLocalizer(Bundle, "de")
	msg, err := de.Localize(&i18n.LocalizeConfig{MessageID: "config.backup.error.accessDenied"})
	require.NoError(t, err)
	assert.Contains(t, msg, "Zugriff verweigert")
}
