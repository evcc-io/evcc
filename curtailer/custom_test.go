package curtailer

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCustomRenamedKeys(t *testing.T) {
	setter := map[string]any{"source": "js", "script": "curtail"}
	getter := map[string]any{"source": "const", "value": "100"}

	_, err := NewConfigurableFromConfig(t.Context(), map[string]any{"curtail": setter, "curtailed": getter})
	require.ErrorContains(t, err, "renamed to curtailpct and curtailedpct")

	_, err = NewConfigurableFromConfig(t.Context(), map[string]any{"curtailpct": setter, "curtailedpct": getter})
	require.NoError(t, err)
}
