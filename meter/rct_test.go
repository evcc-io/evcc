package meter

import (
	"context"
	"encoding/binary"
	"math"
	"net"
	"testing"
	"time"

	"github.com/evcc-io/rct"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRCTTakeRSocStrategy verifies that a repeated BatteryNormal application
// (no intervening non-normal mode) is a no-op instead of a nil dereference (#31471).
func TestRCTTakeRSocStrategy(t *testing.T) {
	m := &RCT{}

	// nothing saved yet
	assert.Nil(t, m.takeRSocStrategy())

	m.setRSocStrategyIfAbsent(4)
	strategy := m.takeRSocStrategy()
	require.NotNil(t, strategy)
	assert.Equal(t, uint8(4), *strategy)

	// second take without an intervening set must not repeat the value or panic
	assert.Nil(t, m.takeRSocStrategy())
}

// TestRCTSetRSocStrategyIfAbsent verifies the saved value is never overwritten
// while still present, matching the original guard's intent.
func TestRCTSetRSocStrategyIfAbsent(t *testing.T) {
	m := &RCT{}

	m.setRSocStrategyIfAbsent(4)
	m.setRSocStrategyIfAbsent(7)

	strategy := m.takeRSocStrategy()
	require.NotNil(t, strategy)
	assert.Equal(t, uint8(4), *strategy)
}

// TestRCTSetRSocStrategyExternal verifies External is never saved as the
// strategy to restore (#35719).
func TestRCTSetRSocStrategyExternal(t *testing.T) {
	m := &RCT{}

	m.setRSocStrategyIfAbsent(rct.SOCTargetExternal)
	assert.Nil(t, m.takeRSocStrategy())
}

// TestRCTSocStrategyToRestore verifies BatteryNormal resets a stuck External
// strategy but leaves other user-chosen strategies untouched (#35719).
func TestRCTSocStrategyToRestore(t *testing.T) {
	current := func(s uint8) func() (uint8, error) {
		return func() (uint8, error) { return s, nil }
	}

	m := &RCT{}

	// saved value wins
	m.setRSocStrategyIfAbsent(rct.SOCTargetSchedule)
	s, err := m.socStrategyToRestore(current(rct.SOCTargetExternal))
	require.NoError(t, err)
	require.NotNil(t, s)
	assert.Equal(t, rct.SOCTargetSchedule, *s)

	// nothing saved, current External: reset to Internal
	s, err = m.socStrategyToRestore(current(rct.SOCTargetExternal))
	require.NoError(t, err)
	require.NotNil(t, s)
	assert.Equal(t, rct.SOCTargetInternal, *s)

	// nothing saved, current other: no write
	s, err = m.socStrategyToRestore(current(rct.SOCTargetConstant))
	require.NoError(t, err)
	assert.Nil(t, s)
}

// TestRCTConnectionOutlivesContext verifies the shared connection stays usable
// after the device that created it is gone, e.g. after testing a config.
func TestRCTConnectionOutlivesContext(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		var rdb rct.DatagramBuilder
		rdb.Build(&rct.Datagram{
			Cmd:  rct.Response,
			Id:   rct.BatterySoC,
			Data: binary.BigEndian.AppendUint32(nil, math.Float32bits(0.5)),
		})

		// answer each request
		buf := make([]byte, 1024)
		for {
			if _, err := conn.Read(buf); err != nil {
				return
			}
			if _, err := conn.Write(rdb.Bytes()); err != nil {
				return
			}
		}
	}()

	ctx, cancel := context.WithCancel(t.Context())
	first, err := RCTConnection(ctx, l.Addr().String(), time.Second)
	require.NoError(t, err)

	cancel()
	time.Sleep(100 * time.Millisecond) // connection routines observe ctx

	second, err := RCTConnection(t.Context(), l.Addr().String(), time.Second)
	require.NoError(t, err)
	require.Same(t, first, second)

	soc, err := queryRCT(rct.BatterySoC, second.QueryFloat32)
	require.NoError(t, err)
	assert.Equal(t, float32(0.5), soc)
}
