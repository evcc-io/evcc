package e3dc

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/sirupsen/logrus"
	"github.com/spali/go-rscp/rscp"
	"github.com/spf13/cast"
)

// controlInterval is the scheduled interval between control cycles.
const controlInterval = time.Second

// controlRefreshInterval periodically re-sends an unchanged setpoint to keep it active.
const controlRefreshInterval = 8 * time.Second

// e3dcPowerMode is the value sent in EMS_REQ_SET_POWER_MODE.
type e3dcPowerMode uint8

const (
	// e3dcPowerModeAuto gives battery control back to the E3/DC energy manager.
	e3dcPowerModeAuto e3dcPowerMode = 0
	// e3dcPowerModeIdle prevents both charging and discharging.
	e3dcPowerModeIdle e3dcPowerMode = 1
	// e3dcPowerModeDischarge requests battery discharge.
	e3dcPowerModeDischarge e3dcPowerMode = 2
	// e3dcPowerModeSolarCharge allows charging from PV without grid charging.
	e3dcPowerModeSolarCharge e3dcPowerMode = 3
	// e3dcPowerModeGridCharge allows charging from PV and the grid.
	e3dcPowerModeGridCharge e3dcPowerMode = 4
)

// controlState is an internal state of the battery regulation state machine.
type controlState uint8

const (
	// controlAutomatic lets the E3/DC energy manager control the battery.
	controlAutomatic controlState = iota
	// controlIdle prevents both charging and discharging.
	controlIdle
	// controlCharge actively charges the battery.
	controlCharge
	// controlDischarge discharges the battery to reduce high grid import.
	controlDischarge
	// controlDelay holds the battery idle before discharge support starts.
	controlDelay
)

// String returns the readable label used for logs for a control state.
func (s controlState) String() string {
	switch s {
	case controlAutomatic:
		return "AUTO"
	case controlIdle:
		return "IDLE"
	case controlCharge:
		return "CHARGE"
	case controlDischarge:
		return "DISCHARGE"
	case controlDelay:
		return "DELAY"
	default:
		return "UNKNOWN"
	}
}

// ControlConfig contains the settings used by the E3/DC battery control loop.
type ControlConfig struct {
	// DischargeLimit caps requested discharge power when set to a positive value.
	DischargeLimit uint32
	// MaxGridPower is the import threshold that starts delayed discharge support.
	MaxGridPower float64
	// SupportTimeout is how long grid import must exceed MaxGridPower before discharge.
	SupportTimeout time.Duration
	// MinSoc is evcc's configured minimum; the controller combines it with the E3/DC reserve at startup.
	MinSoc float64
	// MaxSoc is the optional SoC cutoff; 0 defaults to 100, which disables an additional cutoff.
	MaxSoc float64
}

// controlInputs holds the measurements used during one control decision.
type controlInputs struct {
	batterySoc float64
	gridPower  float64
}

// batteryControl owns the state and configuration used exclusively by the control goroutine.
type batteryControl struct {
	connection *Connection
	config     ControlConfig
	// mode is the latest requested evcc mode; state tracks the controller's current action.
	mode  api.BatteryMode
	state controlState
	// stateSince records when the current state began.
	stateSince time.Time
	// wantedPower is the discharge target adjusted by half the measured grid power.
	wantedPower float64
	// These limits are read from E3/DC system specs during startup.
	maxCharge    uint32
	maxDischarge uint32
	// minSoc is the effective evcc/E3/DC minimum captured during startup.
	minSoc float64
	// These fields cache the assumed or last successfully sent setpoint for deduplication and refresh.
	lastPowerMode e3dcPowerMode
	lastPower     int32
	lastPowerSent time.Time
	modeResult    chan error
}

var modeRequestResults = struct {
	sync.Mutex
	requests map[*Connection]chan error
}{requests: make(map[*Connection]chan error)}

// SetBatteryMode queues a validated target mode; a newer request replaces an unprocessed one.
func (m *Connection) SetBatteryMode(mode api.BatteryMode) error {
	switch mode {
	case api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge, api.BatteryHoldCharge:
	default:
		return fmt.Errorf("invalid battery mode: %s", mode)
	}

	result := make(chan error, 1)
	m.modeMu.Lock()
	modeRequestResults.Lock()
	if previous := modeRequestResults.requests[m]; previous != nil {
		previous <- errors.New("battery mode request superseded")
	}
	modeRequestResults.requests[m] = result
	modeRequestResults.Unlock()

	select {
	case m.modeUpdates <- mode:
	default:
		select {
		case <-m.modeUpdates:
		default:
		}
		m.modeUpdates <- mode
	}
	m.modeMu.Unlock()

	return <-result
}

// StartControl reads fixed device limits and reserve once, validates SoC limits, then starts the control loop.
func (m *Connection) StartControl(config ControlConfig) error {
	m.controlOnce.Do(func() {
		if config.MaxSoc == 0 {
			config.MaxSoc = 100
		}
		if math.IsNaN(config.MinSoc) || math.IsInf(config.MinSoc, 0) ||
			math.IsNaN(config.MaxSoc) || math.IsInf(config.MaxSoc, 0) ||
			config.MinSoc < 0 || config.MinSoc > 100 ||
			config.MaxSoc < 0 || config.MaxSoc > 100 ||
			config.MinSoc > config.MaxSoc {
			m.controlErr = errors.New("invalid e3dc battery soc limits")
			return
		}

		maxCharge, maxDischarge, err := m.sysSpecs()
		if err != nil {
			m.controlErr = fmt.Errorf("read e3dc system specs: %w", err)
			return
		}

		reserveSoc, err := m.EmergencyPowerReserveSoc()
		if err != nil {
			m.controlErr = fmt.Errorf("read e3dc emergency power reserve: %w", err)
			return
		}
		minSoc := effectiveMinSoc(config.MinSoc, reserveSoc)
		if minSoc > config.MaxSoc {
			m.controlErr = fmt.Errorf("effective minimum battery soc %.1f%% exceeds maximum %.1f%%", minSoc, config.MaxSoc)
			return
		}

		go m.controlLoop(config, maxCharge, maxDischarge, minSoc)
	})

	return m.controlErr
}

// effectiveMinSoc returns the stricter of evcc's minimum SoC and the E3/DC reserve.
func effectiveMinSoc(evccMinSoc, e3dcReserveSoc float64) float64 {
	return max(evccMinSoc, e3dcReserveSoc)
}

// controlLoop initializes private state and starts a cycle on each tick or promptly after a mode update.
func (m *Connection) controlLoop(config ControlConfig, maxCharge, maxDischarge uint32, minSoc float64) {
	control := batteryControl{
		connection:    m,
		config:        config,
		mode:          api.BatteryNormal,
		maxCharge:     maxCharge,
		maxDischarge:  maxDischarge,
		minSoc:        minSoc,
		lastPowerMode: e3dcPowerModeAuto,
		lastPowerSent: time.Now(),
	}
	ticker := time.NewTicker(controlInterval)
	defer ticker.Stop()

	for {
		control.applyPendingMode()

		err := control.controlCycle(time.Now())
		control.finishModeRequest(err)
		if err != nil {
			logrus.WithError(err).Error("e3dc control cycle")
		}

		select {
		case mode := <-m.modeUpdates:
			control.applyModeUpdate(&mode)
		case <-ticker.C:
		}
	}
}

// controlCycle reads current inputs and sends the desired power when it changes or needs refreshing.
func (m *batteryControl) controlCycle(now time.Time) error {
	m.applyPendingMode()
	if m.mode == api.BatteryNormal {
		return m.sendAutomatic(now)
	}

	// Keep the last setpoint on read errors; E3/DC returns to AUTO after 10 seconds without an update,
	// e.g. if the networks is completely gone.
	readings, err := m.connection.controlReadings()
	if err != nil {
		return err
	}
	m.applyPendingMode()
	if m.mode == api.BatteryNormal {
		return m.sendAutomatic(now)
	}

	emergencyStatus, err := parseEmergencyPowerStatus(readings[0])
	if err != nil {
		return err
	}

	// Hand control back to E3/DC before applying evcc's reserve floor so emergency supply can use the reserve.
	if emergencyStatus != 2 {
		return m.sendAutomatic(now)
	}

	inputs, err := m.parseControlInputs(readings[1:])
	if err != nil {
		return err
	}

	if handled, err := m.applyReserveLimit(inputs, now); handled {
		return err
	}

	return m.applyBatteryMode(inputs, now)
}

// applyPendingMode drains queued updates and keeps the latest mode without waiting for a timer tick.
func (m *batteryControl) applyPendingMode() {
	m.applyModeUpdate(nil)
}

// applyModeUpdate records the latest queued mode and captures its result channel.
func (m *batteryControl) applyModeUpdate(initial *api.BatteryMode) {
	m.connection.modeMu.Lock()
	defer m.connection.modeMu.Unlock()

	if initial != nil {
		m.mode = *initial
	}
	for {
		select {
		case mode := <-m.connection.modeUpdates:
			m.mode = mode
		default:
			modeRequestResults.Lock()
			m.modeResult = modeRequestResults.requests[m.connection]
			delete(modeRequestResults.requests, m.connection)
			modeRequestResults.Unlock()
			return
		}
	}
}

// finishModeRequest delivers the result of the cycle that applied a requested mode.
func (m *batteryControl) finishModeRequest(err error) {
	if m.modeResult != nil {
		m.modeResult <- err
		m.modeResult = nil
	}
}

// parseControlInputs validates SoC and grid power returned by the RSCP control request.
func (m *batteryControl) parseControlInputs(readings []rscp.Message) (controlInputs, error) {
	if len(readings) != 2 {
		return controlInputs{}, fmt.Errorf("invalid e3dc control measurement count: %d", len(readings))
	}
	values, err := rscpValues(readings, cast.ToFloat64E)
	if err != nil {
		return controlInputs{}, err
	}
	batterySoc, gridPower := values[0], values[1]
	inputs := controlInputs{batterySoc: batterySoc, gridPower: gridPower}
	if math.IsNaN(batterySoc) || math.IsInf(batterySoc, 0) ||
		batterySoc < 0 || batterySoc > 100 {
		return inputs, errors.New("invalid e3dc battery soc")
	}
	if math.IsNaN(gridPower) || math.IsInf(gridPower, 0) {
		return inputs, errors.New("invalid e3dc grid power")
	}

	return inputs, nil
}

// applyReserveLimit prevents discharge at the effective minimum SoC in explicit modes.
func (m *batteryControl) applyReserveLimit(inputs controlInputs, now time.Time) (bool, error) {
	if !reserveReached(inputs.batterySoc, m.minSoc) {
		return false, nil
	}

	m.wantedPower = 0
	switch m.mode {
	case api.BatteryHoldCharge:
		m.setControlState(controlIdle, now)
		return true, m.sendPowerControl(e3dcPowerModeIdle, 0, now)
	default:
		return true, m.applyBatteryMode(inputs, now)
	}
}

// reserveReached reports whether SoC is at or within the safety margin above the reserve.
func reserveReached(soc, minSoc float64) bool {
	return soc <= minSoc+0.5
}

// setControlState records and logs a state transition.
func (m *batteryControl) setControlState(state controlState, now time.Time) {
	if m.state != state {
		logrus.WithFields(logrus.Fields{
			"from": m.state.String(),
			"to":   state.String(),
		}).Debug("e3dc control state")
		m.state = state
		m.stateSince = now
	}
}

func (m *batteryControl) sendAutomatic(now time.Time) error {
	m.wantedPower = 0
	m.setControlState(controlAutomatic, now)
	return m.sendPowerControl(e3dcPowerModeAuto, 0, now)
}

// dischargeLimit returns the lower of the device limit and the optional configured limit.
func (m *batteryControl) dischargeLimit() float64 {
	limit := float64(m.maxDischarge)
	if m.config.DischargeLimit > 0 {
		limit = min(limit, float64(m.config.DischargeLimit))
	}
	return limit
}

// applyBatteryMode translates an explicit evcc mode into an E3/DC mode and power setpoint.
func (m *batteryControl) applyBatteryMode(inputs controlInputs, now time.Time) error {
	var powerMode e3dcPowerMode
	var setpoint int32

	switch m.mode {
	case api.BatteryHoldDischarge:
		m.wantedPower = 0
		// Use solar-only charging to prevent discharge while still accepting PV surplus.
		if chargeState(inputs, m.config.MaxSoc) == controlIdle {
			m.setControlState(controlIdle, now)
			powerMode = e3dcPowerModeIdle
		} else {
			m.setControlState(controlCharge, now)
			powerMode, setpoint = e3dcPowerModeSolarCharge, powerValue(float64(m.maxCharge))
		}
	case api.BatteryCharge:
		m.wantedPower = 0
		// Request grid charging unless an optional maximum below 100% has been reached.
		if chargeState(inputs, m.config.MaxSoc) == controlIdle {
			m.setControlState(controlIdle, now)
			powerMode = e3dcPowerModeIdle
		} else {
			m.setControlState(controlCharge, now)
			powerMode, setpoint = e3dcPowerModeGridCharge, powerValue(float64(m.maxCharge))
		}
	case api.BatteryHoldCharge:
		return m.applyHoldChargeMode(inputs, now)
	default:
		// Modes are validated before entering the loop; return an error if that invariant breaks.
		return fmt.Errorf("invalid battery mode: %s", m.mode)
	}

	return m.sendPowerControl(powerMode, setpoint, now)
}

// applyHoldChargeMode delays discharge support until grid import stays above its threshold.
func (m *batteryControl) applyHoldChargeMode(inputs controlInputs, now time.Time) error {
	if reserveReached(inputs.batterySoc, m.minSoc) {
		m.wantedPower = 0
		m.setControlState(controlIdle, now)
		return m.sendPowerControl(e3dcPowerModeIdle, 0, now)
	}

	switch m.state {
	case controlDischarge:
		// Grid power is positive for import and negative for export. Adjust the target
		// in the opposite direction of the resulting grid flow.
		m.wantedPower = min(m.wantedPower+math.Round(inputs.gridPower/2), m.dischargeLimit())
		if m.wantedPower <= m.config.MaxGridPower {
			m.wantedPower = 0
			m.setControlState(controlIdle, now)
		}
	case controlDelay:
		if inputs.gridPower+20 < m.config.MaxGridPower {
			m.wantedPower = 0
			m.setControlState(controlIdle, now)
		} else if now.Sub(m.stateSince) >= m.config.SupportTimeout {
			if inputs.gridPower > m.config.MaxGridPower {
				m.wantedPower = inputs.gridPower
				m.setControlState(controlDischarge, now)
			} else {
				m.wantedPower = 0
				m.setControlState(controlIdle, now)
			}
		}
	default:
		if inputs.gridPower > m.config.MaxGridPower {
			m.wantedPower = 0
			m.setControlState(controlDelay, now)
		} else {
			m.wantedPower = 0
			m.setControlState(controlIdle, now)
		}
	}

	if m.state == controlDischarge {
		power := powerValue(m.wantedPower)
		if power > 0 {
			return m.sendPowerControl(e3dcPowerModeDischarge, power, now)
		}
		m.wantedPower = 0
		m.setControlState(controlIdle, now)
	}

	return m.sendPowerControl(e3dcPowerModeIdle, 0, now)
}

// sendPowerControl skips unchanged AUTO setpoints and refreshes other modes at their deadline.
func (m *batteryControl) sendPowerControl(mode e3dcPowerMode, power int32, now time.Time) error {
	if mode == m.lastPowerMode && power == m.lastPower {
		if mode == e3dcPowerModeAuto || now.Sub(m.lastPowerSent) < controlRefreshInterval {
			return nil
		}
	}

	if err := m.connection.setPowerControl(mode, power); err != nil {
		return err
	}
	m.lastPowerMode = mode
	m.lastPower = power
	m.lastPowerSent = now
	return nil
}

// chargeState stops charging when maximum SoC has been reached.
func chargeState(inputs controlInputs, maxSoc float64) controlState {
	if inputs.batterySoc >= maxSoc {
		return controlIdle
	}
	return controlCharge
}

// powerValue clamps a requested power to the non-negative range of an RSCP int32 value.
func powerValue(power float64) int32 {
	const maxInt32 = int32(1<<31 - 1)

	if power <= 0 {
		return 0
	}
	if power > float64(maxInt32) {
		return maxInt32
	}
	return int32(power)
}

// setPowerControl sends a dynamic E3/DC mode and power request over RSCP.
func (m *Connection) setPowerControl(mode e3dcPowerMode, power int32) error {
	request := e3dcPowerControl(mode, power)
	response, err := m.retryMessage(request)
	if err != nil {
		return err
	}
	return rscpError(*response)
}

// e3dcPowerControl builds the RSCP request containing only mode and power setpoint fields.
func e3dcPowerControl(mode e3dcPowerMode, power int32) rscp.Message {
	return *rscp.NewMessage(rscp.EMS_REQ_SET_POWER, []rscp.Message{
		*rscp.NewMessage(rscp.EMS_REQ_SET_POWER_MODE, uint8(mode)),
		*rscp.NewMessage(rscp.EMS_REQ_SET_POWER_VALUE, power),
	})
}
