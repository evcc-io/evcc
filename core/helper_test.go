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

	chain := func(limits ...*float64) api.Circuit {
		var parent api.Circuit
		for _, limit := range slices.Backward(limits) {
			c := api.NewMockCircuit(ctrl)
			c.EXPECT().EffectiveMaxPower().Return(limit).AnyTimes()
			c.EXPECT().GetParent().Return(parent).AnyTimes()
			parent = c
		}
		return parent
	}

	// root with configured max power and active 0W HEMS limit
	dimmed := func(maxPower float64) api.Circuit {
		root := api.NewMockCircuit(ctrl)
		root.EXPECT().EffectiveMaxPower().Return(new(0.0)).AnyTimes()
		root.EXPECT().GetMaxPower().Return(maxPower).AnyTimes()
		root.EXPECT().GetParent().Return(nil).AnyTimes()

		c := api.NewMockCircuit(ctrl)
		c.EXPECT().EffectiveMaxPower().Return(new(11000.0)).AnyTimes()
		c.EXPECT().GetParent().Return(root).AnyTimes()
		return c
	}
	assert.Equal(t, 5000.0, circuitChainMaxPower(dimmed(5000)), "0W limit, configured max power")
	assert.Equal(t, 11000.0, circuitChainMaxPower(dimmed(0)), "0W limit, no max power")

	for _, tc := range []struct {
		name   string
		limits []*float64 // child first, nil = unlimited
		res    float64
	}{
		{"no circuit", nil, 0},
		{"unlimited", []*float64{nil, nil}, 0},
		{"own limit", []*float64{new(11000.0), nil}, 11000},
		{"lower parent limit", []*float64{new(11000.0), new(7000.0)}, 7000},
		{"unlimited child", []*float64{nil, new(7000.0)}, 7000},
		{"lower child limit", []*float64{new(4000.0), new(7000.0)}, 4000},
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
