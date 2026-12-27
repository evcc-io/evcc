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

type dutyCycleCharger struct {
	api.Charger
	dutyCycle float64
}

func (c *dutyCycleCharger) GetDutyCycle() float64 { return c.dutyCycle }

func TestDutyCycleLogSuffix(t *testing.T) {
	lp := &Loadpoint{charger: &dutyCycleCharger{dutyCycle: 26.6}}
	assert.Equal(t, " (duty cycle: 26.6%)", lp.dutyCycleLogSuffix())

	// charger is not controlled by duty cycle
	lp.charger = &featureCharger{}
	assert.Empty(t, lp.dutyCycleLogSuffix())
}
