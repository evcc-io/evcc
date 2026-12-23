package charger

import (
	"testing"

	"github.com/evcc-io/evcc/charger/sma"
	"github.com/stretchr/testify/assert"
)

func TestSmaModbusPower(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		minCurrent, voltage, maxPower float64
		switchable                    bool
		current                       float64
		phases                        int
		power                         float64
	}{
		{"3p min raised to threshold", 6, 230, 11000, true, 6, 3, 4347},
		{"3p above threshold", 6, 230, 11000, true, 10, 3, 6900},
		{"3p max power", 6, 230, 11000, true, 16, 3, 11000},
		{"1p min", 6, 230, 11000, true, 6, 1, 1380},
		{"1p below threshold", 6, 230, 11000, true, 16, 1, 3680},
		{"1p capped below threshold", 6, 230, 11000, true, 32, 1, 4278},
		{"3p reference voltage", 6, 240, 11000, true, 6, 3, 4536},
		{"1p reference voltage", 6, 240, 11000, true, 32, 1, 4464},
		{"3p min current", 8, 230, 11000, true, 6, 3, 5796},
		{"single phase device", 6, 230, 7360, false, 32, 1, 7360},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wb := &SmaModbus{
				limits:     sma.Limits{MinCurrent: tc.minCurrent, Voltage: tc.voltage},
				maxPower:   tc.maxPower,
				switchable: tc.switchable,
			}

			power := wb.calcPower(tc.current, tc.phases)
			assert.InDelta(t, tc.power, power, 1)

			if tc.switchable {
				assert.Equal(t, tc.phases, wb.limits.Phases(power, 0))
			}
		})
	}
}

func TestSmaModbusLowCurrent(t *testing.T) {
	wb := &SmaModbus{limits: sma.Limits{MinCurrent: 6, Voltage: 230}, maxPower: 11000, switchable: true, phases: 3}

	assert.NoError(t, wb.MaxCurrentMillis(2))
	assert.Equal(t, 4347.0, wb.power)
	assert.Error(t, wb.MaxCurrentMillis(0))
}
