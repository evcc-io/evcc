package core

import (
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/types"
	optimizer "github.com/evcc-io/optimizer/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// quarter hour slots with the given import prices
func rateSeries(prices ...float32) optimizer.TimeSeries {
	ts := optimizer.TimeSeries{}
	for _, p := range prices {
		ts.PN = append(ts.PN, p)
		ts.Dt = append(ts.Dt, 900)
		ts.Ft = append(ts.Ft, 0)
		ts.Gt = append(ts.Gt, 100)
	}
	return ts
}

func first[T, U any](a T, _ U) T { return a }

func TestGridChargeWindow(t *testing.T) {
	night, day := float32(0.213e-3), float32(0.313e-3)

	// cheap window of 4 slots, the plan charges 3200 Wh in the last slot at full power (12.8 kW)
	ts := rateSeries(night, night, night, night, day, day)
	res := optimizer.BatteryResult{
		ChargingPower:    []float32{0, 0, 0, 3200, 0, 0},
		DischargingPower: []float32{0, 0, 0, 0, 500, 500},
	}
	share := func(i int) float64 { return float64(res.ChargingPower[i]) }

	t.Run("spreads over the equal-price window", func(t *testing.T) {
		// 3200 Wh over 1 h instead of 12.8 kW for 15 min
		assert.InDelta(t, 3200, first(gridChargeWindow(res, ts, optimizer.GridConfig{}, nil, 0, share)), 1e-6)
	})

	t.Run("remaining window", func(t *testing.T) {
		assert.InDelta(t, 3200*4/3.0, first(gridChargeWindow(res, ts, optimizer.GridConfig{}, nil, 1, share)), 1e-3)
		assert.InDelta(t, 12800, first(gridChargeWindow(res, ts, optimizer.GridConfig{}, nil, 3, share)), 1e-6)
	})

	t.Run("window ends at price change", func(t *testing.T) {
		assert.Zero(t, first(gridChargeWindow(res, ts, optimizer.GridConfig{}, nil, 4, share)))
	})

	t.Run("single cheap slot charges at planned power", func(t *testing.T) {
		ts := rateSeries(day, night, day)
		res := optimizer.BatteryResult{
			ChargingPower:    []float32{0, 3200, 0},
			DischargingPower: []float32{0, 0, 0},
		}
		share := func(i int) float64 { return float64(res.ChargingPower[i]) }
		assert.InDelta(t, 12800, first(gridChargeWindow(res, ts, optimizer.GridConfig{}, nil, 1, share)), 1e-6)
	})

	t.Run("window ends at planned discharge", func(t *testing.T) {
		res := optimizer.BatteryResult{
			ChargingPower:    []float32{800, 0, 800, 0, 0, 0},
			DischargingPower: []float32{0, 200, 0, 0, 0, 0},
		}
		share := func(i int) float64 { return float64(res.ChargingPower[i]) }
		assert.InDelta(t, 3200, first(gridChargeWindow(res, ts, optimizer.GridConfig{}, nil, 0, share)), 1e-6)
	})

	t.Run("capped at import headroom", func(t *testing.T) {
		// 24 kW limit, the plan already imports 22 kW (EV + home) in slot 0 without battery
		grid := optimizer.GridConfig{PMaxImp: 24000}
		gridImport := []float32{5500, 0, 0, 0, 0, 0}
		power, limited := gridChargeWindow(res, ts, grid, gridImport, 0, share)
		assert.InDelta(t, 2000, power, 1e-6)
		assert.True(t, limited)
	})
}

func TestBatteryChargeRate(t *testing.T) {
	for _, tc := range []struct {
		power, maxPower, maxRate, rate float64
		limited, ok                    bool
	}{
		{3200, 12800, 25, 25, false, true},
		{650, 12800, 25, 6, false, true},   // 5.08% rounded up
		{650, 12800, 25, 5, true, true},    // rounded down below the import headroom
		{6400, 12800, 25, 25, false, true}, // capped at max rate
		{10, 12800, 25, 1, false, true},    // at least 1%
		{0, 12800, 25, 0, false, false},
		{1000, 0, 25, 0, false, false}, // no max charge power configured
	} {
		rate, ok := batteryChargeRate(tc.power, tc.maxPower, tc.maxRate, tc.limited)
		require.Equal(t, tc.ok, ok, tc)
		require.Equal(t, tc.rate, rate, tc)
	}
}

func TestSpreadGridCharge(t *testing.T) {
	modes := []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge, api.BatteryHoldCharge}

	t.Run("charge keeps action, sets power", func(t *testing.T) {
		s := types.Suggestion{Action: api.BatteryCharge.String(), Charge: 12800, Grid: 13000}
		spreadGridCharge(&s, 3200, false, modes)
		assert.Equal(t, api.BatteryCharge.String(), s.Action)
		assert.Equal(t, 3200.0, s.GridCharge)
	})

	t.Run("import limit is passed on", func(t *testing.T) {
		s := types.Suggestion{Action: api.BatteryCharge.String(), Charge: 12800, Grid: 13000}
		spreadGridCharge(&s, 2000, true, modes)
		assert.True(t, s.GridChargeLimited)
	})

	t.Run("idle while importing starts charging early", func(t *testing.T) {
		for _, action := range []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge} {
			s := types.Suggestion{Action: action.String(), Grid: 400}
			spreadGridCharge(&s, 650, false, modes)
			assert.Equal(t, api.BatteryCharge.String(), s.Action, action)
			assert.Equal(t, 650.0, s.GridCharge)
		}
	})

	t.Run("discharging battery is left alone", func(t *testing.T) {
		s := types.Suggestion{Action: api.BatteryNormal.String(), Discharge: 400, Grid: 0}
		spreadGridCharge(&s, 650, false, modes)
		assert.Equal(t, api.BatteryNormal.String(), s.Action)
		assert.Zero(t, s.GridCharge)
	})

	t.Run("exporting or holdcharge is left alone", func(t *testing.T) {
		s := types.Suggestion{Action: api.BatteryHoldCharge.String(), Grid: -2000}
		spreadGridCharge(&s, 650, false, modes)
		assert.Equal(t, api.BatteryHoldCharge.String(), s.Action)
	})

	t.Run("no charge mode", func(t *testing.T) {
		s := types.Suggestion{Action: api.BatteryNormal.String(), Grid: 400}
		spreadGridCharge(&s, 650, false, []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge})
		assert.Equal(t, api.BatteryNormal.String(), s.Action)
	})

	t.Run("no planned grid charge", func(t *testing.T) {
		s := types.Suggestion{Action: api.BatteryNormal.String(), Grid: 400}
		spreadGridCharge(&s, 0, false, modes)
		assert.Equal(t, api.BatteryNormal.String(), s.Action)
	})
}
