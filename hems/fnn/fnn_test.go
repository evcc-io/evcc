package fnn

import (
	"math"
	"testing"

	"github.com/evcc-io/evcc/core/site"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/hems/hems"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubSite implements site.API for testing — only GetGridPower is exercised.
type stubSite struct {
	site.API
}

func (s *stubSite) GetGridPower() float64 { return 0 }

func boolG(v bool) func() (bool, error) {
	return func() (bool, error) { return v, nil }
}

// TestCurtailmentNotConfigured verifies that without W3 no curtailment
// statement is made, while dimming via W4 remains available.
func TestCurtailmentNotConfigured(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	fnn, err := NewFnn(t.Context(), &stubSite{}, 1e3, 1e3, nil, nil, nil, boolG(true), 0)
	require.NoError(t, err)

	assert.Nil(t, fnn.CurtailedPercent())
	assert.Nil(t, fnn.MaxProductionPower())
	assert.Nil(t, hems.Curtailed(fnn))

	assert.NotNil(t, fnn.MaxConsumptionPower())
	assert.NotNil(t, hems.Dimmed(fnn))
}

// TestDimmingNotConfigured verifies that without W4 no dimming statement is
// made, while curtailment via W3 remains available.
func TestDimmingNotConfigured(t *testing.T) {
	fnn, err := NewFnn(t.Context(), &stubSite{}, 0, 1e3, boolG(false), nil, nil, nil, 0)
	require.NoError(t, err)

	assert.Nil(t, fnn.MaxConsumptionPower())
	assert.Nil(t, hems.Dimmed(fnn))

	assert.NotNil(t, fnn.CurtailedPercent())
	assert.NotNil(t, hems.Curtailed(fnn))
}

// TestProductionNominalMaxMissing verifies that S1/S2 require generator power
// to convert their percentage into a watt limit, while W3 alone does not.
func TestProductionNominalMaxMissing(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	_, err := NewFnn(t.Context(), &stubSite{}, 0, 0, boolG(false), boolG(false), nil, nil, 0)
	assert.Error(t, err)

	_, err = NewFnn(t.Context(), &stubSite{}, 0, 0, boolG(false), nil, boolG(false), nil, 0)
	assert.Error(t, err)

	fnn, err := NewFnn(t.Context(), &stubSite{}, 0, 0, boolG(true), nil, nil, nil, 0)
	require.NoError(t, err)
	assert.Equal(t, new(0.0), fnn.MaxProductionPower())
}

// TestCurtailmentWithoutW3 verifies that S1 and S2 are evaluated without W3.
func TestCurtailmentWithoutW3(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	for _, tc := range []struct {
		s1, s2  bool
		percent int
		power   float64
	}{
		{false, false, 100, 0},
		{true, false, 60, 6e3},
		{false, true, 30, 3e3},
		{true, true, 30, 3e3},
	} {
		fnn, err := NewFnn(t.Context(), &stubSite{}, 0, 1e4, nil, boolG(tc.s1), boolG(tc.s2), nil, 0)
		require.NoError(t, err)

		assert.Equal(t, new(tc.percent), fnn.CurtailedPercent(), tc)
		assert.Equal(t, new(tc.power), fnn.MaxProductionPower(), tc)
		assert.Nil(t, fnn.MaxConsumptionPower())
	}
}

// TestConfigInputs verifies that any curtail input is sufficient, but not a
// configuration without any input.
func TestConfigInputs(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	for _, tc := range []struct {
		config  map[string]any
		err     bool
		percent int
	}{
		{map[string]any{}, true, 0},
		{map[string]any{"s1": map[string]any{"source": "const", "value": true}}, false, 60},
		{map[string]any{"s2": map[string]any{"source": "const", "value": false}}, false, 100},
	} {
		tc.config["productionnominalmax"] = 1e4

		fnn, err := NewFromConfig(t.Context(), tc.config, &stubSite{})
		if tc.err {
			assert.Error(t, err, tc.config)
			continue
		}

		require.NoError(t, err)
		assert.Equal(t, new(tc.percent), fnn.CurtailedPercent(), tc.config)
	}
}

// TestProductionNominalMaxInvalid verifies that a non-finite productionnominalmax
// is rejected.
func TestProductionNominalMaxInvalid(t *testing.T) {
	for _, tc := range []struct {
		nominal float64
	}{
		{math.NaN()},
		{math.Inf(1)},
		{math.Inf(-1)},
	} {
		_, err := NewFnn(t.Context(), &stubSite{}, 0, tc.nominal, boolG(false), boolG(false), nil, nil, 0)
		assert.Error(t, err, tc.nominal)

		// the deprecated maxcurtailpower must not replace an invalid productionnominalmax
		_, err = NewFromConfig(t.Context(), map[string]any{
			"productionnominalmax": tc.nominal,
			"maxcurtailpower":      1e4,
			"s1":                   map[string]any{"source": "const", "value": false},
		}, &stubSite{})
		assert.Error(t, err, tc.nominal)
	}
}
