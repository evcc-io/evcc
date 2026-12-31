package charger

import (
	"math"
	"net"
	"testing"

	"github.com/andig/mbserver"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/evcc-io/evcc/util/sponsor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHeartbeatInitialState ensures that chargers enabled before startup are not disabled by the first heartbeat
func TestHeartbeatInitialState(t *testing.T) {
	sponsor.Subject = "test"

	h := &hycHandler{RequestHandler: new(mbserver.DummyHandler)}

	l, err := net.Listen("tcp", "localhost:0")
	require.NoError(t, err)
	srv, err := mbserver.New(h)
	require.NoError(t, err)
	// never stopped, see hycOnce
	require.NoError(t, srv.Start(l))

	uri := l.Addr().String()
	bits := math.Float32bits(16)

	for _, tc := range []struct {
		name  string
		limit map[uint16]uint16
		curr  float64
		state func() (bool, float64, error)
	}{
		{
			"alfen", map[uint16]uint16{alfenRegAmpsConfig: uint16(bits >> 16), alfenRegAmpsConfig + 1: uint16(bits)}, 16,
			func() (bool, float64, error) {
				c, err := NewAlfen(t.Context(), modbus.TcpSettings{URI: uri, ID: 1})
				if err != nil {
					return false, 0, err
				}
				wb := c.(*Alfen)
				return wb.enabled, wb.curr, nil
			},
		},
		{
			"chargex", map[uint16]uint16{chargexRegTargetPower + 1: 11040}, 6,
			func() (bool, float64, error) {
				c, err := NewChargeX(t.Context(), modbus.TcpSettings{URI: uri, ID: 1}, 1)
				if err != nil {
					return false, 0, err
				}
				wb := c.(*ChargeX)
				return wb.enabled, wb.curr, nil
			},
		},
		{
			"delta", map[uint16]uint16{1000 + deltaRegEvseChargingPowerLimit + 1: 11040}, 6,
			func() (bool, float64, error) {
				c, err := NewDelta(t.Context(), modbus.Settings{URI: uri, ID: 1}, 1)
				if err != nil {
					return false, 0, err
				}
				wb := c.(*Delta)
				return wb.enabled, wb.curr, nil
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.holding = tc.limit
			enabled, curr, err := tc.state()
			require.NoError(t, err)
			assert.True(t, enabled, "enabled")
			assert.Equal(t, tc.curr, curr, "current")

			h.holding = make(map[uint16]uint16)
			enabled, _, err = tc.state()
			require.NoError(t, err)
			assert.False(t, enabled, "disabled")
		})
	}
}
