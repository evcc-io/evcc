package meter

import (
	"context"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/require"
)

// TestBatteryChargeRate covers the charge rate setter: it needs a battery mode and is clamped to maxchargerate
func TestBatteryChargeRate(t *testing.T) {
	ctx := context.TODO()

	js := func(script string) map[string]any {
		return map[string]any{"source": "js", "vm": "chargerate", "script": script}
	}

	base := func() map[string]any {
		return map[string]any{
			"power":             map[string]any{"source": "const", "value": 0},
			"soc":               map[string]any{"source": "const", "value": 42},
			"batterychargerate": js(`log = (typeof log === "undefined" ? "" : log) + "R" + batteryChargeRate + ";"`),
		}
	}

	t.Run("requires battery mode", func(t *testing.T) {
		_, err := NewConfigurableFromConfig(ctx, base())
		require.ErrorContains(t, err, "requires batteryMode")
	})

	t.Run("clamped to max rate", func(t *testing.T) {
		cc := base()
		cc["batterymode"] = js(`batteryMode`)
		cc["batterymodes"] = []string{"normal", "charge"}
		cc["maxchargerate"] = 25

		m, err := NewConfigurableFromConfig(ctx, cc)
		require.NoError(t, err)

		ctrl, ok := api.Cap[api.BatteryChargeRateController](m)
		require.True(t, ok)
		require.Equal(t, 25.0, ctrl.MaxChargeRate())

		for _, rate := range []float64{5, 40, -1} {
			require.NoError(t, ctrl.SetBatteryChargeRate(rate))
		}

		var lc plugin.Config
		require.NoError(t, util.DecodeOther(js("log"), &lc))
		logG, err := lc.StringGetter(ctx)
		require.NoError(t, err)

		log, err := logG()
		require.NoError(t, err)
		require.Equal(t, "R5;R25;R0;", log)
	})

	t.Run("max rate defaults to 100", func(t *testing.T) {
		cc := base()
		cc["batterymode"] = js(`batteryMode`)
		cc["batterymodes"] = []string{"normal", "charge"}

		m, err := NewConfigurableFromConfig(ctx, cc)
		require.NoError(t, err)

		ctrl, ok := api.Cap[api.BatteryChargeRateController](m)
		require.True(t, ok)
		require.Equal(t, 100.0, ctrl.MaxChargeRate())
	})
}
