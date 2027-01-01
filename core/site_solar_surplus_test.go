package core

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
)

func TestSolarSurplus(t *testing.T) {
	// 4h of 5 kW pv, 1 kW home, the last slot closes the series and carries no energy
	start := time.Now().Add(time.Hour).Truncate(time.Hour)
	var rates api.Rates
	for i := range 17 {
		s := start.Add(time.Duration(i) * tariff.SlotDuration)
		rates = append(rates, api.Rate{Start: s, End: s.Add(tariff.SlotDuration), Value: 5000})
	}

	var profile [96]float64
	for i := range profile {
		profile[i] = 0.25
	}

	battery := func(soc float64, capacity *float64) types.BatteryState {
		res := types.BatteryState{Soc: soc, Devices: []types.Measurement{{Capacity: capacity}}}
		if capacity != nil {
			res.Capacity = *capacity
		}
		return res
	}

	// known demand of 6 kWh
	other := func(mode api.ChargeMode, priority int) *Loadpoint {
		return &Loadpoint{
			log: util.NewLogger("other"), status: api.StatusB, mode: mode, priority: priority,
			minCurrent: minA, maxCurrent: 10, phases: 1, limitEnergy: 6, chargeRemainingEnergy: 6,
		}
	}
	with := func(lp *Loadpoint, f func(*Loadpoint)) *Loadpoint {
		f(lp)
		return lp
	}

	for _, tc := range []struct {
		name     string
		battery  types.BatteryState
		other    *Loadpoint
		expected float64 // kWh
	}{
		{"alone, priority soc without battery", types.BatteryState{}, nil, 16},
		{"battery at priority soc", battery(50, new(10.0)), nil, 16},
		{"battery below priority soc", battery(20, new(10.0)), nil, 13},
		{"battery without capacity", battery(20, nil), nil, 0},
		{"same priority", types.BatteryState{}, other(api.ModeSmart, 1), 10},
		{"lower priority", types.BatteryState{}, other(api.ModeSmart, 0), 16},
		{"lower priority fast", types.BatteryState{}, other(api.ModeNow, 0), 10},
		{"off", types.BatteryState{}, other(api.ModeOff, 2), 16},
		{"disconnected", types.BatteryState{}, with(other(api.ModeSmart, 2), func(lp *Loadpoint) { lp.status = api.StatusA }), 16},
		{"unknown demand", types.BatteryState{}, with(other(api.ModeSmart, 1), func(lp *Loadpoint) { lp.limitEnergy = 0 }), 4 * (4 - 2.3)},
		{"battery and same priority", battery(20, new(10.0)), other(api.ModeSmart, 1), 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lp := &Loadpoint{log: util.NewLogger("foo"), priority: 1}

			site := &Site{
				log:               util.NewLogger("foo"),
				tariffs:           &tariff.Tariffs{Solar: &solarTariff{rates: rates}},
				homeProfileCached: func() (*[96]float64, error) { return &profile, nil },
				loadpoints:        []*Loadpoint{lp, tc.other},
				prioritySoc:       50,
			}
			site.battery = tc.battery

			var energy float64
			for _, r := range site.SolarSurplus(lp) {
				energy += max(0, r.Value) * r.End.Sub(r.Start).Hours() / 1e3
			}
			assert.InDelta(t, tc.expected, energy, 1e-3)
		})
	}
}
