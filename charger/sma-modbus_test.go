package charger

import (
	"testing"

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
				minCurrent: tc.minCurrent,
				voltage:    tc.voltage,
				maxPower:   tc.maxPower,
				switchable: tc.switchable,
			}

			power := wb.calcPower(tc.current, tc.phases)
			assert.InDelta(t, tc.power, power, 1)

			if tc.switchable {
				assert.Equal(t, tc.phases, wb.phasesFor(power))
			}
		})
	}
}

func TestSmaModbusPhases(t *testing.T) {
	wb := &SmaModbus{minCurrent: 6, voltage: 230}

	for _, tc := range []struct {
		power          float64
		phases, result int
	}{
		{4312, 3, 1},
		{4313, 3, 3},
		{4313, 1, 1},
		{4346, 1, 1},
		{4347, 1, 3},
	} {
		wb.phases = tc.phases
		assert.Equal(t, tc.result, wb.phasesFor(tc.power), "%+v", tc)
	}
}

func TestSmaModbusLowCurrent(t *testing.T) {
	wb := &SmaModbus{minCurrent: 6, voltage: 230, maxPower: 11000, switchable: true, phases: 3}

	assert.NoError(t, wb.MaxCurrentMillis(2))
	assert.Equal(t, 4347.0, wb.power)
	assert.Error(t, wb.MaxCurrentMillis(0))
}
