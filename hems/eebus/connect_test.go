package eebus

import (
	"bytes"
	"io"
	"testing"
	"time"

	"github.com/enbility/eebus-go/usecases/mocks"
	"github.com/evcc-io/evcc/server/eebus"
	"github.com/evcc-io/evcc/util"
	jww "github.com/spf13/jwalterweatherman"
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
// a wrong ski does not fail the start, so it is named while the Energy Guard never connected.
func TestRun_ReleaseNamesSki(t *testing.T) {
	for _, tc := range []struct {
		name      string
		connected bool
		warning   string
	}{
		{"never connected", false, "energy guard abcd not connected- releasing failsafe limits"},
		{"connected", true, "no limit from energy guard- releasing failsafe limits"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newStartingEEBus(t)
			c.ski = "abcd"

			var warnings bytes.Buffer
			c.log = &util.Logger{Notepad: jww.NewNotepad(jww.LevelWarn, jww.LevelWarn, io.Discard, &warnings, "", 0)}

			if tc.connected {
				withEntityMocks(t, c)
				c.Connect(true)
			}

			require.NoError(t, c.run())
			require.NoError(t, c.run())
			assert.Empty(t, warnings.String(), "no warning within 120s")

			c.statusUpdated = time.Now().Add(-failsafeReleaseTimeout)
			require.NoError(t, c.run())
			require.Equal(t, StatusAutonomous, c.status)

			require.NoError(t, c.run())
			assert.Equal(t, "WARN "+tc.warning+"\n", warnings.String(), "a single warning")
		})
	}
}
