package eebus

import (
	"log/slog"
	"testing"
	"time"

	"github.com/evcc-io/eebus-go/usecases/mocks"
	"github.com/evcc-io/evcc/server/eebus"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/logstash"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withEntityMocks wires CS mocks for Connect, which logs their remote entities
func withEntityMocks(t *testing.T, c *EEBus) {
	t.Helper()

	lpc := mocks.NewCsLPCInterface(t)
	lpp := mocks.NewCsLPPInterface(t)
	lpc.EXPECT().RemoteEntitiesScenarios().Return(nil).Maybe()
	lpp.EXPECT().RemoteEntitiesScenarios().Return(nil).Maybe()
	c.cs = &eebus.ControllableSystem{CsLPCInterface: lpc, CsLPPInterface: lpp}
}

// TestRun_ReleaseNamesSki covers the single warning when "init" is left after 120s ([LPC-906]):
// a wrong ski does not fail the start, so it is named.
func TestRun_ReleaseNamesSki(t *testing.T) {
	c := newStartingEEBus(t)
	c.ski = "abcd"

	c.log = util.NewLogger(t.Name())
	warnings := func() []string {
		var res []string
		for _, e := range logstash.All([]string{t.Name()}, slog.LevelWarn, 0) {
			res = append(res, e.Message)
		}
		return res
	}

	require.NoError(t, c.run())
	require.NoError(t, c.run())
	assert.Empty(t, warnings(), "no warning within 120s")

	c.setStatusUpdated(time.Now().Add(-failsafeReleaseTimeout))
	require.NoError(t, c.run())
	require.Equal(t, StatusAutonomous, c.status())

	require.NoError(t, c.run())
	assert.Equal(t, []string{"LPC: no limit from energy guard abcd- releasing failsafe limit", "LPP: no limit from energy guard abcd- releasing failsafe limit"}, warnings(), "a single warning per use case")
}
