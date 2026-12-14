package charger

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/charger/easee"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/core"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/types"
	"github.com/philippseith/signalr"
)

const easeePhaseRetryDelay = 30 * time.Second

type easeeOCPP struct {
	*OCPP
	ctx          context.Context
	mu           sync.Mutex
	cloud        *Easee
	cloudErr     error
	ready        bool
	pendingPause bool
	phaseRetryAt time.Time
}

func init() {
	registry.AddCtx("ocpp-easee", newEaseeOCPPFromConfig)
}

func newEaseeOCPPFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	local := maps.Clone(other)
	var cloud struct {
		User     string
		Password string
	}
	credentials := make(map[string]any)
	phaseConfig := make(map[string]any)
	for key, value := range local {
		switch strings.ToLower(key) {
		case "user", "password":
			credentials[key] = value
			delete(local, key)
		case "stationid", "forcepowerctrl":
			phaseConfig[key] = value
		}
	}
	if err := util.DecodeOther(credentials, &cloud); err != nil {
		return nil, err
	}
	if cloud.User == "" || cloud.Password == "" {
		return nil, api.ErrMissingCredentials
	}
	var config struct {
		StationId      string
		ForcePowerCtrl bool
	}
	if err := util.DecodeOther(phaseConfig, &config); err != nil {
		return nil, err
	}
	if strings.TrimSpace(config.StationId) == "" {
		return nil, errors.New("Easee cloud phase switching requires an explicit station ID")
	}
	if config.ForcePowerCtrl {
		return nil, errors.New("Easee cloud phase switching requires amp-based OCPP profiles")
	}
	charger, err := NewOCPPFromConfig(ctx, local)
	if err != nil {
		return nil, err
	}
	c := charger.(*OCPP)
	if c.cp.ChargingRateUnit != types.ChargingRateUnitAmperes {
		return nil, errors.New("Easee cloud phase switching requires amp-based OCPP profiles")
	}
	hybrid := &easeeOCPP{OCPP: c, ctx: ctx}
	go hybrid.connectCloud(cloud.User, cloud.Password)
	return hybrid, nil
}

func (c *easeeOCPP) connectCloud(user, password string) {
	log := util.NewLogger("easee-ocpp").Redact(user, password)
	c.superviseCloud(log, func(ctx context.Context) (*Easee, error) {
		cloud, stream, err := prepareEasee(ctx, log, user, password, c.cp.ID(), request.Timeout, false, func() {})
		if err != nil {
			return nil, err
		}
		cloud.stream = stream
		cloud.subscribePhases(ctx)
		stream.Start()
		return cloud, nil
	})
}

func (c *easeeOCPP) superviseCloud(log *util.Logger, open func(context.Context) (*Easee, error)) {
	retry := backoff.NewExponentialBackOff(backoff.WithMaxElapsedTime(0), backoff.WithMaxInterval(time.Minute))
	for c.ctx.Err() == nil {
		ctx, cancel := context.WithCancel(c.ctx)
		cloud, err := open(ctx)
		c.mu.Lock()
		firstFailure := c.cloudErr == nil
		c.cloud, c.cloudErr = cloud, err
		c.mu.Unlock()
		if err == nil {
			err = <-cloud.stream.WaitForState(ctx, signalr.ClientClosed)
			if err == nil {
				err = errors.New("Easee cloud stream closed")
			}
			c.mu.Lock()
			c.cloud, c.cloudErr = nil, err
			c.mu.Unlock()
		}
		cancel()
		if firstFailure {
			log.WARN.Printf("cloud phase switching unavailable: %v", err)
		}
		timer := time.NewTimer(retry.NextBackOff())
		select {
		case <-timer.C:
		case <-c.ctx.Done():
			timer.Stop()
			return
		}
	}
}

func (c *Easee) subscribePhases(ctx context.Context) {
	stateC := make(chan signalr.ClientState, 1)
	stopObserving := c.stream.ObserveStateChanged(stateC)
	go func() {
		defer stopObserving()
		defer c.setStreamConnected(false)
		for {
			select {
			case <-ctx.Done():
				return
			case state := <-stateC:
				c.setStreamConnected(state == signalr.ClientConnected)
				if state != signalr.ClientConnected {
					continue
				}
				select {
				case err := <-c.stream.Send("SubscribeWithCurrentState", c.charger, true):
					if err != nil {
						c.setStreamConnected(false)
						c.log.ERROR.Printf("SubscribeWithCurrentState: %v", err)
					}
				case <-ctx.Done():
					return
				}
			}
		}
	}()
}

func (c *Easee) setStreamConnected(connected bool) {
	c.mux.Lock()
	defer c.mux.Unlock()
	c.streamConnected = connected
	delete(c.obsTime, easee.PHASE_MODE)
	delete(c.obsTime, easee.DYNAMIC_CIRCUIT_CURRENT_P1)
	delete(c.obsTime, easee.DYNAMIC_CIRCUIT_CURRENT_P2)
	delete(c.obsTime, easee.DYNAMIC_CIRCUIT_CURRENT_P3)
}

// phaseState reports cloud settings only after the current subscription has replayed them.
func (c *Easee) phaseState() (int, bool) {
	c.mux.RLock()
	defer c.mux.RUnlock()
	if !c.streamConnected {
		return 0, false
	}
	if c.circuit == 0 {
		_, seen := c.obsTime[easee.PHASE_MODE]
		if c.phaseMode == 1 || c.phaseMode == 3 {
			return c.phaseMode, seen
		}
		return 0, seen
	}
	for i, current := range c.dynamicCircuitCurrent {
		_, seen := c.obsTime[easee.DYNAMIC_CIRCUIT_CURRENT_P1+easee.ObservationID(i)]
		if !seen || math.IsNaN(current) || math.IsInf(current, 0) {
			return 0, false
		}
	}
	currents := c.dynamicCircuitCurrent
	if currents[0] > 0 && currents[1] == 0 && currents[2] == 0 {
		return 1, true
	}
	if currents[0] > 0 && currents[1] > 0 && currents[2] > 0 {
		return 3, true
	}
	return 0, true
}

func (c *easeeOCPP) phaseSwitchAvailable() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	var ready bool
	if c.cloud != nil && !time.Now().Before(c.phaseRetryAt) {
		_, ready = c.cloud.phaseState()
	}
	if ready != c.ready {
		if ready {
			c.log.INFO.Println("Easee cloud phase switching available")
		} else {
			c.log.WARN.Println("Easee cloud phase switching unavailable")
		}
		c.ready = ready
	}
	return ready
}

var _ api.PhaseGetter = (*easeeOCPP)(nil)

func (c *easeeOCPP) GetPhases() (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cloud != nil {
		if phases, ready := c.cloud.phaseState(); ready {
			if c.pendingPause {
				return 0, nil
			}
			return phases, nil
		}
	}
	return 0, api.ErrNotAvailable
}

var _ api.PhaseSwitcher = (*easeeOCPP)(nil)

func (c *easeeOCPP) Phases1p3p(phases int) error {
	return c.switchPhases(phases, c.pauseForPhaseSwitch)
}

func (c *easeeOCPP) pauseForPhaseSwitch() error {
	if err := c.Enable(false); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(c.ctx, request.Timeout)
	defer cancel()
	return waitForOCPPPause(ctx, c.conn.Status)
}

func waitForOCPPPause(ctx context.Context, status func() (core.ChargePointStatus, error)) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if state, err := status(); err == nil {
			switch state {
			case core.ChargePointStatusSuspendedEVSE, core.ChargePointStatusAvailable, core.ChargePointStatusPreparing:
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("confirm OCPP suspension: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func (c *easeeOCPP) switchPhases(phases int, pause func() error) error {
	if phases != 1 && phases != 3 {
		return fmt.Errorf("invalid number of phases: %d", phases)
	}
	if !c.phaseSwitchAvailable() {
		return api.ErrNotAvailable
	}
	c.mu.Lock()
	cloud := c.cloud
	if cloud == nil {
		c.mu.Unlock()
		return api.ErrNotAvailable
	}
	if cloud.circuit == 0 {
		c.pendingPause = true
	}
	c.mu.Unlock()

	err := cloud.writePhases(phases)
	if err == nil {
		err = c.waitForPhases(cloud, phases)
	}
	if err != nil {
		c.mu.Lock()
		c.phaseRetryAt = time.Now().Add(easeePhaseRetryDelay)
		c.mu.Unlock()
		cloud.log.WARN.Printf("cloud phase switching unavailable: %v", err)
		return fmt.Errorf("Easee cloud phase switch: %w", errors.Join(api.ErrNotAvailable, err))
	}
	if cloud.circuit == 0 {
		if err := pause(); err != nil {
			return fmt.Errorf("Easee phase switch pause: %w", err)
		}
	}

	c.mu.Lock()
	c.pendingPause = false
	c.mu.Unlock()
	return nil
}

func (c *easeeOCPP) waitForPhases(cloud *Easee, phases int) error {
	ctx, cancel := context.WithTimeout(c.ctx, request.Timeout)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		actual, ready := cloud.phaseState()
		if !ready {
			return errors.New("Easee cloud phase state lost during switch")
		}
		if actual == phases {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (c *easeeOCPP) Diagnose() {
	c.OCPP.Diagnose()
	ready := c.phaseSwitchAvailable()
	c.mu.Lock()
	defer c.mu.Unlock()
	fmt.Printf("\tEasee cloud phase switching available: %t\n", ready)
	if c.cloudErr != nil {
		fmt.Println("\tEasee cloud initialization failed. See charger logs.")
	}
}
