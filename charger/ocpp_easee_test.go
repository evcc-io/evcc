package charger

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testEaseePhaseCloud struct {
	ready    bool
	closed   <-chan error
	writeErr error
}

func (c *testEaseePhaseCloud) WaitClosed(ctx context.Context) error {
	select {
	case err := <-c.closed:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *testEaseePhaseCloud) PhaseState() (int, bool) {
	return 3, c.ready
}

func (*testEaseePhaseCloud) CircuitControlled() bool { return false }

func (c *testEaseePhaseCloud) SwitchPhases(_ int, pause func() error) error {
	if c.writeErr != nil {
		return c.writeErr
	}
	return pause()
}

func TestEaseeOCPPReopensClosedStream(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hybrid := &easeeOCPP{ctx: ctx}
	attempts := make(chan context.Context, 2)
	done := make(chan struct{})
	go func() {
		defer close(done)
		count := 0
		hybrid.superviseCloud(util.NewLogger("test"), func(attempt context.Context) (easeePhaseCloud, error) {
			count++
			attempts <- attempt
			if count == 1 {
				closed := make(chan error)
				close(closed)
				return &testEaseePhaseCloud{closed: closed}, nil
			}
			<-attempt.Done()
			return nil, attempt.Err()
		})
	}()
	awaitAttempt := func() context.Context {
		t.Helper()
		select {
		case attempt := <-attempts:
			return attempt
		case <-time.After(3 * time.Second):
			t.Fatal("cloud stream was not opened")
			return nil
		}
	}
	first := awaitAttempt()
	second := awaitAttempt()
	require.ErrorIs(t, first.Err(), context.Canceled)
	require.NoError(t, second.Err())
	cancel()
	<-done
}

func TestEaseeOCPPCloudWriteFailure(t *testing.T) {
	log := util.NewLogger("test")
	cloud := &testEaseePhaseCloud{ready: true, writeErr: errors.New("cloud write failed")}
	hybrid := &easeeOCPP{OCPP: &OCPP{log: log}, ctx: t.Context(), cloud: cloud}
	require.True(t, hybrid.phaseSwitchAvailable())
	err := hybrid.switchPhases(3, func() error {
		t.Error("attempted OCPP pause after failed cloud write")
		return nil
	})
	require.ErrorIs(t, err, api.ErrNotAvailable)
	require.ErrorIs(t, err, cloud.writeErr)
	require.False(t, hybrid.phaseSwitchAvailable())
}

func TestEaseeOCPPPhaseRecovery(t *testing.T) {
	cloud := &testEaseePhaseCloud{}
	hybrid := &easeeOCPP{OCPP: &OCPP{log: util.NewLogger("test")}, ctx: t.Context(), cloud: cloud}
	_, err := hybrid.GetPhases()
	require.ErrorIs(t, err, api.ErrNotAvailable)
	cloud.ready = true
	phases, err := hybrid.GetPhases()
	require.NoError(t, err)
	assert.Equal(t, 3, phases)

	pauseErr := errors.New("profile rejected")
	require.ErrorIs(t, hybrid.switchPhases(3, func() error { return pauseErr }), pauseErr)
	phases, err = hybrid.GetPhases()
	require.NoError(t, err)
	assert.Zero(t, phases)

	require.NoError(t, hybrid.switchPhases(3, func() error { return nil }))
	phases, err = hybrid.GetPhases()
	require.NoError(t, err)
	assert.Equal(t, 3, phases)

	cloud.ready = false
	_, err = hybrid.GetPhases()
	require.ErrorIs(t, err, api.ErrNotAvailable)
}

func TestWaitForOCPPPause(t *testing.T) {
	t.Run("waits for EVSE suspension", func(t *testing.T) {
		calls := 0
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		require.NoError(t, waitForOCPPPause(ctx, func() (core.ChargePointStatus, error) {
			calls++
			switch calls {
			case 1:
				return core.ChargePointStatusCharging, nil
			case 2:
				return core.ChargePointStatusSuspendedEV, nil
			default:
				return core.ChargePointStatusSuspendedEVSE, nil
			}
		}))
		require.Equal(t, 3, calls)
	})
	t.Run("cancellation leaves pause unconfirmed", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		require.ErrorIs(t, waitForOCPPPause(ctx, func() (core.ChargePointStatus, error) {
			cancel()
			return core.ChargePointStatusCharging, nil
		}), context.Canceled)
	})
}

func TestEaseeOCPPTemplate(t *testing.T) {
	tmpl, err := templates.ByName(templates.Charger, "ocpp-easee")
	require.NoError(t, err)
	params := map[string]any{
		"stationid":   "EH123456",
		"user":        "test@example.com",
		"password":    "test-password",
		"cloudphases": false,
	}
	rendered, _, err := tmpl.RenderResult(templates.Charger, templates.RenderModeInstance, params)
	require.NoError(t, err)
	assert.Contains(t, string(rendered), "type: ocpp\nstationid: EH123456")
	assert.NotContains(t, string(rendered), "password:")

	params["cloudphases"] = true
	rendered, _, err = tmpl.RenderResult(templates.Charger, templates.RenderModeInstance, params)
	require.NoError(t, err)
	assert.Contains(t, string(rendered), "type: ocpp-easee")
	assert.Contains(t, string(rendered), "stationid: EH123456")
	assert.Contains(t, string(rendered), "meterinterval: 30s")
	assert.Contains(t, string(rendered), "password: test-password")

	params["meterinterval"] = "30s"
	rendered, _, err = tmpl.RenderResult(templates.Charger, templates.RenderModeInstance, params)
	require.NoError(t, err)
	assert.Contains(t, string(rendered), "meterinterval: 30s")
	assert.Equal(t, 1, strings.Count(string(rendered), "meterinterval:"))
}
