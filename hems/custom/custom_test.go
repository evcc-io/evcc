package custom

import (
	"errors"
	"testing"

	"github.com/evcc-io/evcc/core/site"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/hems/hems"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubSite implements site.API for testing, only GetGridPower is exercised.
type stubSite struct {
	site.API
}

func (s *stubSite) GetGridPower() float64 { return 0 }

// TestConsumptionOnly verifies that a custom HEMS without curtailment plugin
// makes no curtailment statement while dimming to the configured limit.
func TestConsumptionOnly(t *testing.T) {
	c := &Custom{
		site:                &stubSite{},
		maxConsumptionPower: func() (float64, error) { return 0, nil },
	}

	assert.Nil(t, c.CurtailedPercent())
	assert.Nil(t, c.MaxProductionPower())
	assert.Nil(t, hems.Curtailed(c))

	c.setConsumptionLimit(0)
	assert.Nil(t, c.MaxConsumptionPower())
	assert.Equal(t, new(false), hems.Dimmed(c))

	c.setConsumptionLimit(1e3)
	assert.Equal(t, new(1e3), c.MaxConsumptionPower())
	assert.Equal(t, new(true), hems.Dimmed(c))

	// plugin returning 0 means not limited
	require.NoError(t, c.runDim())
	assert.Nil(t, c.MaxConsumptionPower())
	assert.Equal(t, new(false), hems.Dimmed(c))
}

// TestCurtailmentOnly verifies that a custom HEMS without consumption plugin
// makes no dimming statement while curtailing production.
func TestCurtailmentOnly(t *testing.T) {
	c := &Custom{
		curtailedPercent:     func() (int64, error) { return 100, nil },
		productionNominalMax: 1e4,
		productionPercent:    new(100),
	}

	assert.Nil(t, c.MaxConsumptionPower())
	assert.Nil(t, hems.Dimmed(c))

	assert.Equal(t, new(100), c.CurtailedPercent())
	assert.Equal(t, new(0.0), c.MaxProductionPower())
	assert.Equal(t, new(false), hems.Curtailed(c))

	c.setProductionLimit(60)
	assert.Equal(t, new(60), c.CurtailedPercent())
	assert.Equal(t, new(6e3), c.MaxProductionPower())
	assert.Equal(t, new(true), hems.Curtailed(c))
}

// TestInvalidPluginValues verifies that out-of-range values are rejected and
// the previous limits retained.
func TestInvalidPluginValues(t *testing.T) {
	c := &Custom{
		maxConsumptionPower: func() (float64, error) { return -1, nil },
		curtailedPercent:    func() (int64, error) { return 101, nil },
		consumptionLimit:    new(0.0),
		productionPercent:   new(100),
	}

	assert.Error(t, c.runDim())
	assert.Equal(t, new(false), hems.Dimmed(c))

	assert.Error(t, c.runCurtail())
	assert.Equal(t, new(100), c.CurtailedPercent())
}

func TestConfigValidation(t *testing.T) {
	_, err := NewCustom(t.Context(), nil, nil, nil, 0, 0)
	assert.Error(t, err)

	_, err = NewCustom(t.Context(), nil, nil, func() (int64, error) { return 100, nil }, 0, 0)
	assert.Error(t, err)
}

// TestUnreadableOnStart verifies that unreadable plugins do not fail the start
// and that no statement is made until they are read.
func TestUnreadableOnStart(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	dimErr, curtailErr := errors.New("dim"), errors.New("curtail")

	c, err := NewCustom(t.Context(), &stubSite{}, func() (float64, error) {
		return 4200, dimErr
	}, func() (int64, error) {
		return 60, curtailErr
	}, 1e4, 0)
	require.NoError(t, err)

	// the device test still reports the plugin
	assert.ErrorIs(t, c.Wait(t.Context()), dimErr)

	for range 2 {
		assert.Nil(t, c.MaxConsumptionPower())
		assert.Nil(t, hems.Dimmed(c))
		assert.Nil(t, c.CurtailedPercent())
		assert.Nil(t, c.MaxProductionPower())
		assert.Error(t, c.run())
	}

	dimErr, curtailErr = nil, nil
	require.NoError(t, c.run())
	assert.Equal(t, new(4200.0), c.MaxConsumptionPower())
	assert.Equal(t, new(60), c.CurtailedPercent())
	assert.Equal(t, new(6e3), c.MaxProductionPower())
}

// TestReadableOnStart verifies that limits are valid and the device test passes
// for readable plugins.
func TestReadableOnStart(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	c, err := NewCustom(t.Context(), &stubSite{}, func() (float64, error) {
		return 4200, nil
	}, func() (int64, error) {
		return 60, nil
	}, 1e4, 0)
	require.NoError(t, err)

	assert.NoError(t, c.Wait(t.Context()))
	assert.Equal(t, new(4200.0), c.MaxConsumptionPower())
	assert.Equal(t, new(60), c.CurtailedPercent())
}
