package smarthome

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnitPowerEnergy(t *testing.T) {
	unit := func(multimeter string) Unit {
		var u Unit
		require.NoError(t, json.Unmarshal([]byte(`{
			"interfaces": {"multimeterInterface": `+multimeter+`},
			"statistics": {
				"powers": [{"period": "hour", "statisticsState": "valid", "values": [1680]}],
				"energies": [{"period": "twoYears", "statisticsState": "valid", "values": [287, 1534]}]
			}
		}`), &u))
		return u
	}

	// meter reading
	u := unit(`{"state": "valid", "power": 2754950, "energy": 4702936}`)

	power, err := unitPower(u)
	require.NoError(t, err)
	assert.InDelta(t, 2754.95, power, 1e-9)

	energy, err := unitEnergy(u)
	require.NoError(t, err)
	assert.InDelta(t, 4702.936, energy, 1e-9)

	// reduced resolution: power from statistics, no meter reading
	u = unit(`{"state": "unknown"}`)

	power, err = unitPower(u)
	require.NoError(t, err)
	assert.InDelta(t, 1.68, power, 1e-9)

	_, err = unitEnergy(u)
	assert.ErrorIs(t, err, api.ErrNotAvailable)
}

func TestHasEnergy(t *testing.T) {
	conn := func(u Unit, err error) *Connection {
		return &Connection{unitG: util.ResettableCached(func() (Unit, error) { return u, err }, time.Minute)}
	}

	valid := Unit{Interfaces: &Interfaces{MultimeterInterface: &MultimeterInterface{State: "valid"}}}
	unknown := Unit{Interfaces: &Interfaces{MultimeterInterface: &MultimeterInterface{State: "unknown"}}}

	assert.True(t, conn(valid, nil).HasEnergy())
	assert.False(t, conn(unknown, nil).HasEnergy())
	assert.True(t, conn(Unit{}, api.ErrNotAvailable).HasEnergy())
}
