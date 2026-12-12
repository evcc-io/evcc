package charger

import (
	"context"
	"errors"
	"fmt"
	"maps"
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
)

const easeePhaseRetryDelay = 30 * time.Second

type easeePhaseCloud interface {
	WaitClosed(context.Context) error
	PhaseState() (int, bool)
	CircuitControlled() bool
	SwitchPhases(int, func() error) error
}

type easeeOCPP struct {
	*OCPP
	ctx          context.Context
	mu           sync.Mutex
	cloud        easeePhaseCloud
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
	c.superviseCloud(log, func(ctx context.Context) (easeePhaseCloud, error) {
		return easee.NewPhaseCloud(ctx, log, user, password, c.cp.ID())
	})
}

func (c *easeeOCPP) superviseCloud(log *util.Logger, open func(context.Context) (easeePhaseCloud, error)) {
	retry := backoff.NewExponentialBackOff(backoff.WithMaxElapsedTime(0), backoff.WithMaxInterval(time.Minute))
	for c.ctx.Err() == nil {
		ctx, cancel := context.WithCancel(c.ctx)
		cloud, err := open(ctx)
		if err != nil {
			cloud = nil
		}
		c.mu.Lock()
		firstFailure := c.cloudErr == nil
		c.cloud, c.cloudErr = cloud, err
		c.mu.Unlock()
		if err == nil {
			err = cloud.WaitClosed(ctx)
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

func (c *easeeOCPP) phaseSwitchAvailable() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	var ready bool
	if c.cloud != nil && !time.Now().Before(c.phaseRetryAt) {
		_, ready = c.cloud.PhaseState()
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
		if phases, ready := c.cloud.PhaseState(); ready {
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
	if !cloud.CircuitControlled() {
		c.pendingPause = true
	}
	c.mu.Unlock()

	var pauseErr error
	err := cloud.SwitchPhases(phases, func() error {
		if err := c.waitForPhases(cloud, phases); err != nil {
			return err
		}
		pauseErr = pause()
		return pauseErr
	})
	if pauseErr != nil {
		return fmt.Errorf("Easee phase switch pause: %w", pauseErr)
	}
	if err == nil && cloud.CircuitControlled() {
		err = c.waitForPhases(cloud, phases)
	}
	if err != nil {
		c.mu.Lock()
		c.phaseRetryAt = time.Now().Add(easeePhaseRetryDelay)
		c.mu.Unlock()
		c.log.WARN.Printf("cloud phase switching unavailable: %v", err)
		return fmt.Errorf("Easee cloud phase switch: %w", errors.Join(api.ErrNotAvailable, err))
	}

	c.mu.Lock()
	c.pendingPause = false
	c.mu.Unlock()
	return nil
}

func (c *easeeOCPP) waitForPhases(cloud easeePhaseCloud, phases int) error {
	ctx, cancel := context.WithTimeout(c.ctx, request.Timeout)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		actual, ready := cloud.PhaseState()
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
