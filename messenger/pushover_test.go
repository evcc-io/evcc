package messenger

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPushoverLink(t *testing.T) {
	m, err := NewFromConfig(t.Context(), "template", map[string]any{
		"template":   "pushover",
		"app":        "app",
		"recipients": []string{"user"},
		"link":       "evcc://loadpoint",
		"linkTitle":  "Open: evcc #1",
	})
	require.NoError(t, err)

	po, ok := m.(*PushOver)
	require.True(t, ok)
	assert.Equal(t, "evcc://loadpoint", po.link)
	assert.Equal(t, "Open: evcc #1", po.linkTitle)

	_, err = NewFromConfig(t.Context(), "template", map[string]any{
		"template":   "pushover",
		"app":        "app",
		"recipients": []string{"user"},
		"linkTitle":  "Open evcc",
	})
	assert.ErrorContains(t, err, "link title requires link")
}
