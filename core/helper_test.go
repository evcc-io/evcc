package core

import (
	"math"
	"slices"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

func TestCircuitChainMaxPower(t *testing.T) {
	ctrl := gomock.NewController(t)

	chain := func(limits ...float64) api.Circuit {
		var parent api.Circuit
		for _, limit := range slices.Backward(limits) {
			c := api.NewMockCircuit(ctrl)
			c.EXPECT().EffectiveMaxPower().Return(limit).AnyTimes()
			c.EXPECT().GetParent().Return(parent).AnyTimes()
			parent = c
		}
		return parent
	}

	for _, tc := range []struct {
		name   string
		limits []float64 // child first
		res    float64
	}{
		{"no circuit", nil, 0},
		{"unlimited", []float64{0, 0}, 0},
		{"own limit", []float64{11000, 0}, 11000},
		{"lower parent limit", []float64{11000, 7000}, 7000},
		{"unlimited child", []float64{0, 7000}, 7000},
		{"lower child limit", []float64{4000, 7000}, 4000},
	} {
		assert.Equal(t, tc.res, circuitChainMaxPower(chain(tc.limits...)), tc.name)
	}
}

func TestValidateExportLimit(t *testing.T) {
	for _, tc := range []struct {
		limit float64 // W
		ok    bool
	}{
		{0, true}, // unset
		{4321, true},
		{maxSitePower, true},
		{maxSitePower + 1, false},
		{-4321, false},
		{math.Inf(1), false},
	} {
		err := validateExportLimit(tc.limit)
		assert.Equal(t, tc.ok, err == nil, "%g W", tc.limit)
	}
}

func TestCurrentToDutyCycle(t *testing.T) {
	tc := []struct {
		current float64
		duty    float64
	}{
		// not charging, no valid pwm
		{-1, 0},
		{0, 0},
		// 6-51A: duty% = current / 0.6
		{6, 10},
		{16, 26.67},
		{32, 53.33},
		{51, 85},
		// 51-80A: duty% = current / 2.5 + 64
		{52, 85}, // not encodable, stays at 51A
		{52.5, 85},
		{63, 89.2},
		{80, 96},
		// above the standard range
		{100, 96},
	}

	for _, tc := range tc {
		assert.InDelta(t, tc.duty, currentToDutyCycle(tc.current), 0.01, "%.1fA", tc.current)
	}
}

func TestDutyCycleLogSuffix(t *testing.T) {
	tc := []struct {
		features []api.Feature
		current  float64
		res      string
	}{
		{nil, 16, " (nominal duty cycle: 26.7%)"},
		{[]api.Feature{api.CoarseCurrent}, 6, " (nominal duty cycle: 10.0%)"},
		// below the minimum current there is no valid pwm
		{nil, 5.9, ""},
		{nil, 0, ""},
		// no control pilot
		{[]api.Feature{api.Heating}, 16, ""},
		{[]api.Feature{api.IntegratedDevice}, 16, ""},
		{[]api.Feature{api.SwitchDevice}, 16, ""},
	}

	for _, tc := range tc {
		lp := &Loadpoint{charger: &featureCharger{features: tc.features}}
		assert.Equal(t, tc.res, lp.dutyCycleLogSuffix(tc.current), "%v %.1fA", tc.features, tc.current)
	}
}
