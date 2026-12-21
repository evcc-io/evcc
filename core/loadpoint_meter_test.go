package core

import (
	"errors"
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/core/metrics"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// staticPhaseCharger embeds a registry but implements api.Meter and api.PhaseCurrents statically (DaheimLaden)
type staticPhaseCharger struct {
	implement.Caps
}

func (*staticPhaseCharger) CurrentPower() (float64, error)               { return 0, nil }
func (*staticPhaseCharger) Currents() (float64, float64, float64, error) { return 1, 2, 3, nil }

// https://github.com/evcc-io/evcc/issues/28915
func TestChargeMeterRegistryCaps(t *testing.T) {
	c := implement.New()
	implement.Has(c, implement.Meter(func() (float64, error) { return 1, nil }))
	implement.Has(c, implement.MeterEnergy(func() (float64, error) { return 2, nil }))

	m := newChargeMeter(c)
	assert.Nil(t, m.fake)

	me, ok := api.Cap[api.MeterEnergy](m)
	require.True(t, ok, "missing registry energy cap")
	f, err := me.TotalEnergy()
	require.NoError(t, err)
	assert.Equal(t, 2.0, f)

	assert.False(t, api.HasCap[api.PhaseCurrents](m))
}

// https://github.com/evcc-io/evcc/issues/29877
func TestChargeMeterStaticCaps(t *testing.T) {
	m := newChargeMeter(&staticPhaseCharger{Caps: implement.New()})
	assert.Nil(t, m.fake)

	pc, ok := api.Cap[api.PhaseCurrents](m)
	require.True(t, ok, "missing static phase currents cap")
	i1, i2, i3, err := pc.Currents()
	require.NoError(t, err)
	assert.Equal(t, []float64{1, 2, 3}, []float64{i1, i2, i3})

	assert.False(t, api.HasCap[api.MeterEnergy](m))
}

func TestChargeMeterFake(t *testing.T) {
	m := newChargeMeter(struct{}{})
	require.NotNil(t, m.fake)

	m.fake.SetPower(42)
	f, err := m.CurrentPower()
	require.NoError(t, err)
	assert.Equal(t, 42.0, f)

	assert.False(t, api.HasCap[api.MeterEnergy](m))
}

type failingMeter struct {
	err error
}

func (m *failingMeter) CurrentPower() (float64, error) { return 1e3, m.err }

func TestChargeEnergyFailedPowerRead(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, metrics.SetupSchema())

	clock := clock.NewMock()
	clock.Set(time.Date(2026, 10, 24, 12, 0, 0, 0, time.Local))
	col, err := metrics.NewCollector(metrics.Loadpoint, "lp", "lp", metrics.WithClock(clock))
	require.NoError(t, err)

	m := new(failingMeter)
	lp := &Loadpoint{
		log:          util.NewLogger("foo"),
		chargeMeter:  newChargeMeter(m),
		chargeEnergy: col,
	}

	cycle := func(err error, expected float64) {
		t.Helper()
		m.err = err
		lp.updateChargeEnergy(lp.UpdateChargePowerAndCurrents())
		energy, _, _ := col.SlotEnergy()
		assert.InDelta(t, expected, energy, 1e-9)
		clock.Add(3 * time.Minute)
	}

	failed := backoff.Permanent(errors.New("timeout"))

	cycle(nil, 0)
	cycle(nil, 0.05)
	cycle(failed, 0.05)
	cycle(failed, 0.05)
	// recovery integrates the last interval only, not the gap
	cycle(nil, 0.10)
}
