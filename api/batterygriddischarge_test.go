package api

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBatteryGridDischargeString(t *testing.T) {
	for value, expected := range map[string]BatteryGridDischarge{
		"off":   BatteryGridDischargeOff,
		"false": BatteryGridDischargeOff,
		"0":     BatteryGridDischargeOff,
		"on":    BatteryGridDischargeOn,
		"true":  BatteryGridDischargeOn,
		"1":     BatteryGridDischargeOn,
		"solar": BatteryGridDischargeSolar,
		"Solar": BatteryGridDischargeSolar,
	} {
		res, err := BatteryGridDischargeString(value)
		require.NoError(t, err, value)
		assert.Equal(t, expected, res, value)
		assert.Equal(t, expected != BatteryGridDischargeOff, res.Enabled(), value)
	}

	_, err := BatteryGridDischargeString("")
	assert.Error(t, err)

	assert.False(t, BatteryGridDischarge("").Enabled())
}
