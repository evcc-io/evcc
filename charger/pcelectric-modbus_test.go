package charger

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPCElectricModbusSetpoint(t *testing.T) {
	for _, tc := range []struct {
		current  uint16
		phases   int
		setpoint uint16
	}{
		{6000, 1, 6000},
		{16000, 1, 16000},
		{6000, 3, 38768},
		{16000, 3, 48768},
	} {
		assert.Equal(t, tc.setpoint, pceEncode(tc.current, tc.phases))

		current, phases := pceDecode(tc.setpoint)
		assert.Equal(t, tc.current, current)
		assert.Equal(t, tc.phases, phases)
	}

	// without phase switching the setpoint carries the current only
	assert.Equal(t, uint16(16000), pceEncode(16000, 0))
}
