package charger

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
)

func TestTuyaDepowStatus(t *testing.T) {
	for _, tc := range []struct {
		code     any
		expected api.ChargeStatus
	}{
		{float64(100), api.StatusA}, {float64(101), api.StatusA},
		{float64(200), api.StatusB}, {float64(204), api.StatusB},
		{float64(300), api.StatusC},
		{float64(501), api.StatusNone}, {nil, api.StatusNone},
	} {
		res, err := tuyaDepowStatus(tc.code)
		assert.Equal(t, tc.expected, res, tc.code)
		assert.Equal(t, tc.expected == api.StatusNone, err != nil, tc.code)
	}
}

func TestTuyaDepowCharging(t *testing.T) {
	for _, tc := range []struct {
		state    any
		expected bool
	}{
		{float64(101), false}, {float64(201), false}, {float64(204), false},
		{float64(300), true}, {float64(403), false}, {nil, false},
	} {
		assert.Equal(t, tc.expected, tuyaDepowCharging(map[string]any{tuyaDepowDpWorkState: tc.state}), tc.state)
	}
}

func TestTuyaDepowFrozen(t *testing.T) {
	wb := &TuyaDepow{log: util.NewLogger("test")}
	now := time.Now()

	wb.checkFrozen(100, now)
	wb.checkFrozen(100, now.Add(tuyaDepowFrozenTimeout))
	assert.False(t, wb.frozen, "within timeout")

	wb.checkFrozen(100, now.Add(tuyaDepowFrozenTimeout+time.Second))
	assert.True(t, wb.frozen, "timeout exceeded")

	wb.checkFrozen(110, now.Add(tuyaDepowFrozenTimeout+2*time.Second))
	assert.False(t, wb.frozen, "duration advanced")

	wb.checkFrozen(110, now.Add(2*tuyaDepowFrozenTimeout+3*time.Second))
	assert.True(t, wb.frozen, "frozen before session end")

	wb.resetFrozen()
	wb.checkFrozen(110, now.Add(time.Hour+time.Second))
	assert.False(t, wb.frozen, "new session starts fresh")
}

func TestTuyaDepowLimits(t *testing.T) {
	for _, tc := range []struct {
		dps      map[string]any
		min, max int64
	}{
		{map[string]any{}, 6, 16},
		{map[string]any{"107": "[6, 8, 10, 13, 16]", "152": float64(16)}, 6, 16},
		{map[string]any{"107": "[6, 8, 10, 13, 16]", "152": float64(12)}, 6, 12},
		{map[string]any{"107": "[6, 8, 10, 13, 16, 20, 25, 32]", "152": float64(32)}, 6, 32},
		{map[string]any{"107": "[6, 8, 10, 13]", "152": float64(15)}, 6, 15},
		{map[string]any{"107": "[6, 8, 10, 13]"}, 6, 13},
		{map[string]any{"107": "[6, 8, 10, 13, 16]", "152": float64(40)}, 6, 32},
	} {
		minCurrent, maxCurrent := tuyaDepowLimits(tc.dps)
		assert.Equal(t, tc.min, minCurrent, tc.dps)
		assert.Equal(t, tc.max, maxCurrent, tc.dps)
	}
}

func TestTuyaDepowCurrent(t *testing.T) {
	steps := "[6, 8, 10, 13, 16]"
	for _, tc := range []struct {
		dps               map[string]any
		current, expected int64
	}{
		{map[string]any{"107": steps}, 5, 6},
		{map[string]any{"107": steps}, 11, 11},
		{map[string]any{"107": steps}, 12, 12},
		{map[string]any{"107": steps}, 14, 14},
		{map[string]any{"107": steps}, 15, 15},
		{map[string]any{"107": steps}, 32, 16},
		{map[string]any{"107": steps, "152": float64(12)}, 15, 12},
	} {
		assert.Equal(t, tc.expected, tuyaDepowCurrent(tc.dps, tc.current), tc.current)
	}
}
