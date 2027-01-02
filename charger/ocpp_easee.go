package charger

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/charger/easee"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/core"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/types"
)

const easeePhaseRetryDelay = 30 * time.Second

type easeeOCPP struct {
	*OCPP
	ctx          context.Context
	mu           sync.Mutex
	cloud        *Easee
	cloudErr     error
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
		case "stationid":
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
		StationId string
	}
	if err := util.DecodeOther(phaseConfig, &config); err != nil {
		return nil, err
	}
	if strings.TrimSpace(config.StationId) == "" {
		return nil, errors.New("Easee cloud phase switching requires an explicit station ID")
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
	ctx, cancel := context.WithCancel(c.ctx)
	cloud, err := NewEasee(ctx, user, password, c.cp.ID(), request.Timeout, false)
	defer func() {
		if err != nil {
			cancel()
		}
	}()

	if err != nil {
		util.NewLogger("easee-ocpp").Redact(user, password).WARN.Printf("cloud phase switching unavailable: %v", err)
		cloud = nil
	}
	c.mu.Lock()
	c.cloud, c.cloudErr = cloud, err
	c.mu.Unlock()
}

// phaseSwitchAvailable requires c.mu to be held.
func (c *easeeOCPP) phaseSwitchAvailable() bool {
	return c.cloud != nil && !time.Now().Before(c.phaseRetryAt)
}

// Enabled implements the api.Charger interface.
func (c *easeeOCPP) Enabled() (bool, error) {
	// Easee reports SuspendedEVSE both while waiting to start and after a 0 A stop.
	if status, err := c.conn.Status(); err == nil && status == core.ChargePointStatusSuspendedEVSE {
		if c.profileSet {
			return c.profileCurrent > 0, nil
		}
		// The charger can retain a profile across an evcc restart.
		if limit, err := c.conn.GetScheduleLimit(60); err == nil {
			return limit > 0, nil
		}
	}
	return c.OCPP.Enabled()
}

// StatusReason implements the api.StatusReasoner interface.
func (c *easeeOCPP) StatusReason() (api.Reason, error) {
	res, err := c.OCPP.StatusReason()
	if err != nil || res != api.ReasonUnknown {
		return res, err
	}

	// Easee delays charging by several minutes when starting at 6 A.
	if status, err := c.conn.Status(); err != nil || status != core.ChargePointStatusSuspendedEVSE {
		return api.ReasonUnknown, err
	}

	return waitingForCharger(c)
}

var _ api.PhaseGetter = (*easeeOCPP)(nil)

func (c *easeeOCPP) GetPhases() (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cloud == nil {
		return 0, api.ErrNotAvailable
	}
	if c.pendingPause {
		return 0, nil
	}
	return c.cloud.GetPhases()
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
	c.mu.Lock()
	if !c.phaseSwitchAvailable() {
		c.mu.Unlock()
		return api.ErrNotAvailable
	}
	cloud := c.cloud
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

	if actual, _ := cloud.GetPhases(); cloud.circuit != 0 && actual != phases {
		// Circuit writes can succeed without a SignalR settings observation.
		refreshEaseeCircuitCurrents(ctx, cloud)
	}

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		actual, err := cloud.GetPhases()
		if err != nil {
			return err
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

func refreshEaseeCircuitCurrents(ctx context.Context, cloud *Easee) {
	ids := [...]easee.ObservationID{easee.DYNAMIC_CIRCUIT_CURRENT_P1, easee.DYNAMIC_CIRCUIT_CURRENT_P2, easee.DYNAMIC_CIRCUIT_CURRENT_P3}
	var observed [3]time.Time
	cloud.mux.RLock()
	for i, id := range ids {
		observed[i] = cloud.obsTime[id]
	}
	cloud.mux.RUnlock()

	uri := fmt.Sprintf("%s/sites/%d/circuits/%d/settings", easee.API, cloud.site, cloud.circuit)
	req, err := request.New(http.MethodGet, uri, nil, request.AcceptJSON)
	if err != nil {
		return
	}
	var settings easee.CircuitSettings
	if err := cloud.DoJSON(req.WithContext(ctx), &settings); err != nil {
		return
	}
	currents := [...]*float64{settings.DynamicCircuitCurrentP1, settings.DynamicCircuitCurrentP2, settings.DynamicCircuitCurrentP3}
	if currents[0] == nil || currents[1] == nil || currents[2] == nil {
		return
	}

	cloud.mux.Lock()
	defer cloud.mux.Unlock()
	for i, id := range ids {
		if !cloud.obsTime[id].Equal(observed[i]) {
			return
		}
	}
	for i, current := range currents {
		cloud.dynamicCircuitCurrent[i] = *current
	}
}

func (c *easeeOCPP) Diagnose() {
	c.OCPP.Diagnose()
	c.mu.Lock()
	defer c.mu.Unlock()
	fmt.Printf("\tEasee cloud phase switching available: %t\n", c.phaseSwitchAvailable())
	if c.cloudErr != nil {
		fmt.Println("\tEasee cloud initialization failed. See charger logs.")
	}
}
