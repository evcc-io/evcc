package meter

import (
	"testing"

	"github.com/spali/go-rscp/rscp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestE3dcPowerLimits(t *testing.T) {
	for _, tc := range []struct {
		name              string
		limits            batteryPowerLimits
		ac                float64
		charge, discharge float64
	}{
		{"device", batteryPowerLimits{}, 0, 3000, 4000},
		{"charge configured", batteryPowerLimits{MaxChargePower: 2000}, 0, 2000, 4000},
		{"discharge configured", batteryPowerLimits{MaxDischargePower: 2000}, 0, 3000, 2000},
		{"both configured", batteryPowerLimits{MaxChargePower: 5000, MaxDischargePower: 6000}, 0, 5000, 6000},
		{"capped at ac rating", batteryPowerLimits{}, 3500, 3000, 3500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var maxACPower func() float64
			if tc.ac > 0 {
				maxACPower = func() float64 { return tc.ac }
			}

			// sys specs already read
			m := &E3dc{maxCharge: 3000, maxDischarge: 4000}

			charge, discharge, err := m.powerLimits(tc.limits, maxACPower)()
			require.NoError(t, err)
			assert.Equal(t, tc.charge, charge)
			assert.Equal(t, tc.discharge, discharge)
		})
	}
}

func TestE3dcParseSysSpecs(t *testing.T) {
	spec := func(name string, value int32) rscp.Message {
		return *rscp.NewMessage(rscp.EMS_SYS_SPEC, []rscp.Message{
			*rscp.NewMessage(rscp.EMS_SYS_SPEC_NAME, name),
			*rscp.NewMessage(rscp.EMS_SYS_SPEC_VALUE_INT, value),
		})
	}

	m := new(E3dc)
	assert.ErrorIs(t, m.parseSysSpecs(nil), errRatingUnavailable)

	require.NoError(t, m.parseSysSpecs([]rscp.Message{
		spec("maxBatChargePower", 3000),
		spec("maxBatDischargPower", 4000),
	}))
	assert.EqualValues(t, 3000, m.maxCharge)
	assert.EqualValues(t, 4000, m.maxDischarge)
}
