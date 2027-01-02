package fnn

import (
	"errors"
	"math"
	"testing"
	"testing/synctest"
	"time"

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

// relayG is a relay with controllable state
type relayG struct {
	active bool
	err    error
}

func (r *relayG) get() (bool, error) { return r.active, r.err }

// run is a single pass of the control loop
func run(c *Fnn) error { return errors.Join(c.runCurtail(), c.runDim()) }

// TestUnreadableOnStart verifies that unreadable relays do not fail the start:
// the dim limit applies, curtailment makes no statement until W3 is read.
func TestUnreadableOnStart(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	w3, w4 := &relayG{err: errors.New("w3")}, &relayG{err: errors.New("w4")}

	fnn, err := NewFnn(t.Context(), &stubSite{}, 4200, 1e4, w3.get, nil, nil, w4.get, 0)
	require.NoError(t, err)

	// the device test still reports the relay
	assert.ErrorIs(t, fnn.Wait(t.Context()), w4.err)

	assert.Equal(t, new(true), hems.Dimmed(fnn))
	assert.Equal(t, new(4200.0), fnn.MaxConsumptionPower())
	assert.Nil(t, fnn.CurtailedPercent())
	assert.Nil(t, fnn.MaxProductionPower())

	// the device test leaves no session behind, the control loop starts it
	assert.Zero(t, fnn.smartgridConsumptionID)
	assert.Error(t, run(fnn))
	assert.NotZero(t, fnn.smartgridConsumptionID)
	assert.Equal(t, new(4200.0), fnn.MaxConsumptionPower())
	assert.Nil(t, fnn.CurtailedPercent())

	w3.err, w4.err = nil, nil
	require.NoError(t, run(fnn))

	assert.Zero(t, fnn.smartgridConsumptionID)
	assert.Equal(t, new(false), hems.Dimmed(fnn))
	assert.Equal(t, new(100), fnn.CurtailedPercent())
	assert.Equal(t, new(0.0), fnn.MaxProductionPower())
}

// TestCurtailUnreadableOnStart verifies that an unreadable W3 neither fails the
// start nor dims, and that the device test reports it.
func TestCurtailUnreadableOnStart(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	w3 := &relayG{err: errors.New("w3")}

	fnn, err := NewFnn(t.Context(), &stubSite{}, 4200, 1e4, w3.get, nil, nil, boolG(false), 0)
	require.NoError(t, err)

	assert.ErrorIs(t, fnn.Wait(t.Context()), w3.err)
	assert.Equal(t, new(false), hems.Dimmed(fnn))
	assert.Nil(t, fnn.CurtailedPercent())
}

// TestUnreadable verifies that relays which are no longer readable apply the dim
// limit after the timeout, while curtailment keeps its level.
func TestUnreadable(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	for _, curtailed := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			w3, w4 := &relayG{active: curtailed}, new(relayG)

			fnn, err := NewFnn(t.Context(), &stubSite{}, 4200, 1e4, w3.get, nil, nil, w4.get, 0)
			require.NoError(t, err)
			assert.NoError(t, fnn.Wait(t.Context()))

			percent := fnn.CurtailedPercent()
			w3.err, w4.err = errors.New("w3"), errors.New("w4")

			assert.Error(t, run(fnn))
			assert.Equal(t, new(false), hems.Dimmed(fnn))
			assert.Equal(t, percent, fnn.CurtailedPercent())

			// a reading restarts the timeout
			time.Sleep(2 * time.Minute)
			w4.err = nil
			_ = run(fnn)
			w4.err = errors.New("w4")

			time.Sleep(2 * time.Minute)
			assert.Error(t, run(fnn))
			assert.Equal(t, new(false), hems.Dimmed(fnn))

			time.Sleep(time.Second)
			assert.Error(t, run(fnn))
			assert.Equal(t, new(4200.0), fnn.MaxConsumptionPower())
			assert.Equal(t, percent, fnn.CurtailedPercent())

			w3.err, w4.err = nil, nil
			require.NoError(t, run(fnn))
			assert.Equal(t, new(0.0), fnn.MaxConsumptionPower())
			assert.Equal(t, percent, fnn.CurtailedPercent())
		})
	}
}
