package loadpoint

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSplitConfigUI(t *testing.T) {
	payload := map[string]any{
		"title": "Water Heater",
		"ui": map[string]any{
			"minTemp": 20.0,
			"maxTemp": 45.0,
		},
	}

	dynamic, other, err := SplitConfig(payload)
	require.NoError(t, err)

	assert.Equal(t, 20.0, dynamic.UI.MinTemp)
	assert.Equal(t, 45.0, dynamic.UI.MaxTemp)
	assert.NotContains(t, other, "ui")
}

// TestSplitConfigAlwaysCharge guards that alwaysCharge is treated as dynamic
// config. It is persisted per loadpoint (and, for database-configured loadpoints,
// written back into the config blob by the pv/minpv self-heal migration), so it
// must not reach the strict static decode in NewLoadpointFromConfig.
func TestSplitConfigAlwaysCharge(t *testing.T) {
	payload := map[string]any{
		"charger":      "wallbox",
		"alwaysCharge": "on",
	}

	dynamic, other, err := SplitConfig(payload)
	require.NoError(t, err)

	assert.Equal(t, "on", dynamic.AlwaysCharge)
	assert.NotContains(t, other, "alwaysCharge")
}

func TestSplitConfigPlanStrategy(t *testing.T) {
	want := api.PlanStrategy{Continuous: true, Precondition: time.Hour}

	for _, tc := range []struct {
		name     string
		strategy any
	}{
		{"stored", map[string]any{"continuous": true, "precondition": 3600}},
		{"in memory", want},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dynamic, static, err := SplitConfig(map[string]any{"charger": "foo", "planStrategy": tc.strategy})
			require.NoError(t, err)
			assert.Equal(t, want, dynamic.PlanStrategy)
			assert.Equal(t, map[string]any{"charger": "foo"}, static)
		})
	}
}

// TestSplitConfigSolarShareHysteresis verifies that an omitted hysteresis is distinguished from zero
func TestSplitConfigSolarShareHysteresis(t *testing.T) {
	dynamic, _, err := SplitConfig(map[string]any{"title": "foo"})
	require.NoError(t, err)
	assert.Nil(t, dynamic.SolarShareHysteresis)

	dynamic, _, err = SplitConfig(map[string]any{"solarShareHysteresis": 0})
	require.NoError(t, err)
	assert.Equal(t, new(0.0), dynamic.SolarShareHysteresis)
}
