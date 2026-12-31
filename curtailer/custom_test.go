package curtailer

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCustomRenamedKeys(t *testing.T) {
	setter := map[string]any{"source": "js", "script": "curtail"}
	getter := map[string]any{"source": "const", "value": "100"}

	_, err := NewConfigurableFromConfig(t.Context(), map[string]any{"curtail": setter, "curtailed": getter})
	require.ErrorContains(t, err, "renamed to curtailpercent and curtailedpercent")

	// only the setter renamed
	_, err = NewConfigurableFromConfig(t.Context(), map[string]any{"curtailpercent": setter, "curtailed": getter})
	require.ErrorContains(t, err, "renamed to curtailpercent and curtailedpercent")

	_, err = NewConfigurableFromConfig(t.Context(), map[string]any{"curtailpercent": setter, "curtailedpercent": getter})
	require.NoError(t, err)
}
