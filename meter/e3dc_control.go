package meter

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/spali/go-rscp/rscp"
	"github.com/spf13/cast"
)

const (
	e3dcControlInterval        = time.Second
	e3dcControlRefreshInterval = 8 * time.Second
	e3dcControlInitInterval    = 4 * time.Second
)

var errE3dcSessionChanged = errors.New("e3dc connection changed")

var errBatteryModeChanged = errors.New("battery mode changed")

type e3dcEmergencyStates uint8

const (
	emergencyNotPossible         e3dcEmergencyStates = 0
	activeEmergency              e3dcEmergencyStates = 1
	noEmergency                  e3dcEmergencyStates = 2
	emergencyNotAvailable        e3dcEmergencyStates = 3
	emergencySwitchInIslandState e3dcEmergencyStates = 4
)

type e3dcPowerMode uint8

const (
	e3dcPowerModeAuto        e3dcPowerMode = 0
	e3dcPowerModeIdle        e3dcPowerMode = 1
	e3dcPowerModeDischarge   e3dcPowerMode = 2
	e3dcPowerModeSolarCharge e3dcPowerMode = 3
	e3dcPowerModeGridCharge  e3dcPowerMode = 4
)

type e3dcControlState uint8

const (
	controlAutomatic e3dcControlState = iota
	controlIdle
	controlCharge
	controlDischarge
)

// String returns the active control state for logs. A pending transition leaves this state unchanged.
func (s e3dcControlState) String() string {
	switch s {
	case controlAutomatic:
		return "AUTO"
	case controlIdle:
		return "IDLE"
	case controlCharge:
		return "CHARGE"
	case controlDischarge:
		return "DISCHARGE"
	default:
		return "UNKNOWN"
	}
}

// A zero deadline is inactive. Only the controller loop waits on a channel.
type e3dcDeadline struct {
	at time.Time
}

// e3dcAfter sets a deadline relative to the supplied time so a cycle can use one time reference.
func e3dcAfter(now time.Time, delay time.Duration) e3dcDeadline {
	return e3dcDeadline{at: now.Add(delay)}
}

// pending returns false for inactive deadlines and as soon as the deadline is reached.
func (d e3dcDeadline) pending(now time.Time) bool {
	return now.Before(d.at)
}

// earlier chooses the next wake-up, ignoring inactive deadlines.
func (d e3dcDeadline) earlier(other e3dcDeadline) e3dcDeadline {
	if d.at.IsZero() || (!other.at.IsZero() && other.at.Before(d.at)) {
		return other
	}
	return d
}

// tick returns a one-shot timer channel or nil to disable the timer case in the control loop.
func (d e3dcDeadline) tick() <-chan time.Time {
	if d.at.IsZero() {
		return nil
	}
	return time.After(time.Until(d.at))
}

type e3dcTransition struct {
	target   e3dcControlState
	deadline e3dcDeadline
}

type e3dcControlInputs struct {
	batterySoc float64
	gridPower  int64
}

type batteryControl struct {
	device *E3dc

	modeMu       sync.Mutex
	mode         api.BatteryMode
	modeRevision uint64
	modeWake     chan struct{}

	state      e3dcControlState
	transition e3dcTransition

	wantedPower      int64
	configuredMinSoc float64
	settingsSession  uint64
	minSoc           float64
	maxSoc           float64
	minCharge        uint32
	minDischarge     uint32
	maxCharge        uint32
	maxDischarge     uint32
	maxGridPower     int64
	minFeedInPower   int64
	supportTimeout   time.Duration
	powerLimits      func() (float64, float64, error)
	dischargeLimit   uint32

	lastReading   time.Time
	lastPowerMode e3dcPowerMode
	lastPower     int32
	refresh       e3dcDeadline
	retryAt       e3dcDeadline

	stop chan struct{}
	done chan struct{}
}

// startControl validates and snapshots the configured limits before starting the controller in normal mode.
func (m *E3dc) startControl(socLimits, batteryPowerLimits func() (float64, float64, error), maxGridPower, minFeedInPower int64, supportTimeout time.Duration) error {
	minSoc, maxSoc := 0.0, 100.0
	if socLimits != nil {
		var err error
		minSoc, maxSoc, err = socLimits()
		if err != nil {
			return err
		}
	}
	if maxSoc == 0 {
		maxSoc = 100
	}
	if math.IsNaN(minSoc) || math.IsInf(minSoc, 0) ||
		math.IsNaN(maxSoc) || math.IsInf(maxSoc, 0) ||
		minSoc < 0 || minSoc > 100 || maxSoc < 0 || maxSoc > 100 || minSoc > maxSoc {
		return errors.New("invalid e3dc battery soc limits")
	}

	if batteryPowerLimits != nil {
		templateMaxCharge, templateMaxDischarge, err := batteryPowerLimits()
		if err != nil {
			return fmt.Errorf("get configured battery power limits: %w", err)
		}
		if _, err := effectivePowerLimit(^uint32(0), templateMaxCharge); err != nil {
			return fmt.Errorf("invalid template maximum charge power: %w", err)
		}
		if _, err := effectivePowerLimit(^uint32(0), templateMaxDischarge); err != nil {
			return fmt.Errorf("invalid template maximum discharge power: %w", err)
		}
		batteryPowerLimits = func() (float64, float64, error) {
			return templateMaxCharge, templateMaxDischarge, nil
		}
	}

	control := &batteryControl{
		device:           m,
		mode:             api.BatteryNormal,
		modeWake:         make(chan struct{}, 1),
		configuredMinSoc: minSoc,
		maxSoc:           maxSoc,
		maxGridPower:     maxGridPower,
		minFeedInPower:   minFeedInPower,
		supportTimeout:   supportTimeout,
		powerLimits:      batteryPowerLimits,
		dischargeLimit:   m.dischargeLimit,
		stop:             make(chan struct{}),
		done:             make(chan struct{}),
	}
	m.control = control
	go control.run()
	return nil
}

// effectiveBatteryPowerLimits applies template limits to the device maxima and caps discharge separately.
func effectiveBatteryPowerLimits(deviceMaxCharge, deviceMaxDischarge uint32, templateLimits func() (float64, float64, error), dischargeLimit uint32) (uint32, uint32, error) {
	effectiveMaxCharge, effectiveMaxDischarge := deviceMaxCharge, deviceMaxDischarge
	if templateLimits != nil {
		templateMaxCharge, templateMaxDischarge, err := templateLimits()
		if err != nil {
			return 0, 0, fmt.Errorf("get configured battery power limits: %w", err)
		}
		effectiveMaxCharge, err = effectivePowerLimit(effectiveMaxCharge, templateMaxCharge)
		if err != nil {
			return 0, 0, fmt.Errorf("invalid template maximum charge power: %w", err)
		}
		effectiveMaxDischarge, err = effectivePowerLimit(effectiveMaxDischarge, templateMaxDischarge)
		if err != nil {
			return 0, 0, fmt.Errorf("invalid template maximum discharge power: %w", err)
		}
	}
	if dischargeLimit > 0 {
		effectiveMaxDischarge = min(effectiveMaxDischarge, dischargeLimit)
	}
	return effectiveMaxCharge, effectiveMaxDischarge, nil
}

// effectivePowerLimit treats a zero template limit as unset and never raises the device limit.
func effectivePowerLimit(externalLimit uint32, templateLimit float64) (uint32, error) {
	if math.IsNaN(templateLimit) || math.IsInf(templateLimit, 0) || templateLimit < 0 {
		return 0, fmt.Errorf("must be a finite non-negative value, got %v", templateLimit)
	}
	if templateLimit == 0 || templateLimit >= float64(externalLimit) {
		return externalLimit, nil
	}
	return uint32(templateLimit), nil
}

// run initializes in the background. Mode changes stay queued until settings are available.
func (m *batteryControl) run() {
	defer close(m.done)

	for {
		err := m.loadSettings()
		if err == nil {
			break
		}
		m.device.log.ERROR.Printf("control initialization settings: %v", err)
		select {
		case <-m.stop:
			return
		case <-e3dcAfter(time.Now(), e3dcControlInitInterval).tick():
		}
	}

	var next e3dcDeadline
	var previousRevision uint64
	for {
		select {
		case <-m.stop:
			return
		case <-m.modeWake:
		case <-next.tick():
		}

		mode, revision := m.modeSnapshot()
		select {
		case <-m.stop:
			return
		default:
		}
		// A rejected grid charge must not count as active solar charging in the new mode.
		if revision != previousRevision {
			m.resetRegulation()
			previousRevision = revision
		}
		next = m.step(mode, revision)
	}
}

// resetRegulation discards feedback and pending transitions but preserves the requested mode and retry delay.
func (m *batteryControl) resetRegulation() {
	m.setControlState(controlAutomatic)
	m.wantedPower = 0
	m.lastReading = time.Time{}
	m.refresh = e3dcDeadline{}
}

// step retries the latest mode until it succeeds. Only NORMAL may bypass the device's retry delay.
func (m *batteryControl) step(mode api.BatteryMode, revision uint64) e3dcDeadline {
	now := time.Now()
	if mode != api.BatteryNormal && m.retryAt.pending(now) {
		return m.retryAt
	}

	if mode != api.BatteryNormal && m.settingsSession != m.device.session.Load() {
		m.resetRegulation()
		if err := m.loadSettings(); err != nil {
			m.device.log.ERROR.Printf("reload control settings: %v", err)
			return e3dcAfter(time.Now(), e3dcControlInitInterval)
		}
		now = time.Now()
	}

	err := m.cycle(now, mode, revision)
	if err != nil {
		m.resetRegulation()
	}
	var busy *e3dcBusyError
	switch {
	case errors.As(err, &busy):
		m.retryAt = e3dcAfter(time.Now(), busy.retryAfter)
		m.device.log.DEBUG.Printf("e3dc remote control busy, retry in %s", busy.retryAfter)
		return m.retryAt
	case errors.Is(err, errBatteryModeChanged):
		// The newer request already signalled modeWake.
		return e3dcDeadline{}
	case err != nil:
		m.device.log.ERROR.Printf("control cycle: %v", err)
		return e3dcAfter(time.Now(), e3dcControlInterval)
	case mode == api.BatteryNormal:
		return e3dcDeadline{}
	}
	return e3dcAfter(now, e3dcControlInterval).earlier(m.transition.deadline).earlier(m.refresh)
}

// setMode records the latest requested mode without waiting for initialization or device I/O.
func (m *batteryControl) setMode(mode api.BatteryMode) error {
	m.modeMu.Lock()
	defer m.modeMu.Unlock()

	select {
	case <-m.stop:
		return errors.New("battery controller is stopped")
	default:
	}
	if m.mode != mode {
		m.mode = mode
		m.modeRevision++
		select {
		case m.modeWake <- struct{}{}:
		default:
		}
	}
	return nil
}

// modeSnapshot reads the mode and its revision together so a cycle can detect a superseded request.
func (m *batteryControl) modeSnapshot() (api.BatteryMode, uint64) {
	m.modeMu.Lock()
	defer m.modeMu.Unlock()
	return m.mode, m.modeRevision
}

// stopControl invalidates any computed setpoint before shutdown waits for the loop.
func (m *batteryControl) stopControl() {
	m.modeMu.Lock()
	defer m.modeMu.Unlock()
	close(m.stop)
	m.modeRevision++
}

// cycle computes and sends a setpoint for one mode revision. Normal mode can release control without readings.
func (m *batteryControl) cycle(now time.Time, mode api.BatteryMode, revision uint64) error {
	if mode == api.BatteryNormal {
		powerMode, power, _ := m.targetPowerForMode(now, mode, noEmergency, e3dcControlInputs{})
		m.device.log.TRACE.Printf("e3dc control disabled by battery mode=%s", mode)
		return m.sendPowerControl(powerMode, power, now, revision)
	}

	readings, err := m.device.controlReadings()
	if err != nil {
		return err
	}

	if _, current := m.modeSnapshot(); current != revision {
		return errBatteryModeChanged
	}
	if m.settingsSession != m.device.session.Load() {
		return errE3dcSessionChanged
	}

	status, err := parseEmergencyPowerStatus(readings[0])
	if err != nil {
		return err
	}

	if !isNoEmergency(status) {
		powerMode, power, _ := m.targetPowerForMode(now, mode, status, e3dcControlInputs{})
		m.device.log.TRACE.Printf("e3dc control disabled by emergency mode status=%d", status)
		return m.sendPowerControl(powerMode, power, now, revision)
	}

	m.device.log.TRACE.Printf("e3dc control inputs emergencyStatusRaw=%v batterySocRaw=%v gridPowerRaw=%v",
		readings[0].Value, readings[1].Value, readings[2].Value)

	var inputs e3dcControlInputs
	inputs, err = parseE3dcControlInputs(readings[1:])
	if err != nil {
		return err
	}

	// A stalled read can skip an entire sampling interval without returning an error.
	now = time.Now()
	if !m.lastReading.IsZero() && now.Sub(m.lastReading) >= 2*e3dcControlInterval {
		m.resetRegulation()
	}
	m.lastReading = now
	powerMode, power, err := m.targetPowerForMode(now, mode, status, inputs)
	if err != nil {
		return err
	}

	inputsLog := fmt.Sprintf(" batterySoc=%.1f gridPower=%d", inputs.batterySoc, inputs.gridPower)
	m.device.log.TRACE.Printf("e3dc control decision batteryMode=%s emergencyStatus=%d controlState=%s powerMode=%d power=%d wantedPower=%d%s",
		mode, status, m.state, powerMode, power, m.wantedPower, inputsLog)

	return m.sendPowerControl(powerMode, power, now, revision)
}

// loadSettings preserves the emergency reserve when combining device and configured limits.
// Each recommended minimum is capped at the corresponding effective maximum.
func (m *batteryControl) loadSettings() error {
	m.device.mu.Lock()
	session := m.device.session.Load()
	reserveSoc, settings, err := m.device.controlSettings()
	m.device.mu.Unlock()
	if err != nil {
		return err
	}

	if session != m.device.session.Load() {
		return errE3dcSessionChanged
	}

	maxCharge, maxDischarge, err := effectiveBatteryPowerLimits(settings.maxCharge, settings.maxDischarge, m.powerLimits, m.dischargeLimit)
	if err != nil {
		return err
	}

	minSoc := max(m.configuredMinSoc, reserveSoc)
	if minSoc > m.maxSoc {
		return fmt.Errorf("effective minimum battery soc %.1f%% exceeds maximum %.1f%%", minSoc, m.maxSoc)
	}

	m.settingsSession = session
	m.minSoc = minSoc
	m.maxCharge = maxCharge
	m.maxDischarge = maxDischarge
	m.minCharge = min(settings.minCharge, maxCharge)
	m.minDischarge = min(settings.minDischarge, maxDischarge)
	m.device.log.TRACE.Printf("e3dc effective control power limits charge=%d..%dW discharge=%d..%dW", m.minCharge, m.maxCharge, m.minDischarge, m.maxDischarge)
	return nil
}

// controlReadings requests emergency status, battery SoC and grid power in one RSCP frame, in that order.
func (m *E3dc) controlReadings() ([]rscp.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.retryMessages([]rscp.Message{
		*rscp.NewMessage(rscp.EMS_REQ_EMERGENCY_POWER_STATUS, nil),
		*rscp.NewMessage(rscp.EMS_REQ_BAT_SOC, nil),
		*rscp.NewMessage(rscp.EMS_REQ_POWER_GRID, nil),
	}, rscp.EMS_EMERGENCY_POWER_STATUS, rscp.EMS_BAT_SOC, rscp.EMS_POWER_GRID)
}

// isNoEmergency excludes active backup power and the transition to island operation.
func isNoEmergency(status e3dcEmergencyStates) bool {
	return status != activeEmergency && status != emergencySwitchInIslandState
}

// parseEmergencyPowerStatus decodes the unsigned byte used by the EMS for its emergency state.
func parseEmergencyPowerStatus(message rscp.Message) (e3dcEmergencyStates, error) {
	return rscpValue(message, func(v any) (e3dcEmergencyStates, error) {
		status, ok := v.(uint8)
		if !ok {
			return 0, fmt.Errorf("invalid emergency power status: %T", v)
		}
		return e3dcEmergencyStates(status), nil
	})
}

// parseE3dcControlInputs validates the SoC percentage and reads signed grid power in watts.
func parseE3dcControlInputs(readings []rscp.Message) (e3dcControlInputs, error) {
	if len(readings) != 2 {
		return e3dcControlInputs{}, fmt.Errorf("invalid e3dc control measurement count: %d", len(readings))
	}
	batterySoc, err := rscpValue(readings[0], cast.ToFloat64E)
	if err != nil {
		return e3dcControlInputs{}, err
	}
	gridPower, err := rscpValue(readings[1], cast.ToInt64E)
	if err != nil {
		return e3dcControlInputs{}, err
	}
	inputs := e3dcControlInputs{batterySoc: batterySoc, gridPower: gridPower}
	if math.IsNaN(inputs.batterySoc) || math.IsInf(inputs.batterySoc, 0) || inputs.batterySoc < 0 || inputs.batterySoc > 100 {
		return inputs, errors.New("invalid e3dc battery soc")
	}
	return inputs, nil
}

// targetPowerForMode updates the control state and selects the RSCP mode and wattage.
// Emergency operation and SoC limits take precedence over pending transitions.
func (m *batteryControl) targetPowerForMode(now time.Time, mode api.BatteryMode, emergencyStatus e3dcEmergencyStates, inputs e3dcControlInputs) (e3dcPowerMode, int32, error) {
	if mode == api.BatteryNormal || !isNoEmergency(emergencyStatus) {
		m.setControlState(controlAutomatic)
		m.wantedPower = 0
		return e3dcPowerModeAuto, 0, nil
	}

	if reserveReached(inputs.batterySoc, m.minSoc) && mode == api.BatteryHoldCharge {
		m.setControlState(controlIdle)
		m.wantedPower = 0
		return e3dcPowerModeIdle, 0, nil
	}

	switch mode {
	case api.BatteryHoldDischarge:
		if inputs.batterySoc >= m.maxSoc {
			m.setControlState(controlIdle)
			m.wantedPower = 0
			return e3dcPowerModeIdle, 0, nil
		}
		powerMode, power := m.holdPower(now, mode, inputs)
		return powerMode, power, nil
	case api.BatteryCharge:
		if inputs.batterySoc < m.maxSoc {
			m.setControlState(controlCharge)
			return e3dcPowerModeGridCharge, e3dcPowerValue(int64(m.maxCharge)), nil
		}
		m.setControlState(controlIdle)
		return e3dcPowerModeIdle, 0, nil
	case api.BatteryHoldCharge:
		powerMode, power := m.holdPower(now, mode, inputs)
		return powerMode, power, nil
	default:
		return 0, 0, errInvalidBatteryMode(mode)
	}
}

// holdPower uses grid feedback to charge from surplus in HoldDischarge or cover imports in HoldCharge.
// Grid power determines when to start. The requested battery power determines when to return to idle.
func (m *batteryControl) holdPower(now time.Time, mode api.BatteryMode, inputs e3dcControlInputs) (e3dcPowerMode, int32) {
	nextState := controlDischarge
	minPower, maxPower := int64(m.minDischarge), int64(m.maxDischarge)
	supportPower := inputs.gridPower
	threshold := m.maxGridPower
	if mode == api.BatteryHoldDischarge {
		nextState = controlCharge
		minPower, maxPower = int64(m.minCharge), int64(m.maxCharge)
		supportPower = -inputs.gridPower
		threshold = m.minFeedInPower
	}

	if m.state == nextState {
		m.wantedPower = max(0, min(m.wantedPower+supportPower/2, maxPower))
		// The minimum setpoint alone must not cancel the cooldown.
		if m.wantedPower > max(threshold, minPower) {
			m.transition = e3dcTransition{}
		} else if m.transitionTo(now, controlIdle) {
			m.wantedPower = 0
		}
	} else {
		m.wantedPower = 0
		if m.state != controlIdle {
			m.setControlState(controlIdle)
		}
		if supportPower > threshold {
			if m.transitionTo(now, nextState) {
				m.wantedPower = min(int64(math.Round(float64(supportPower)*0.75)), maxPower)
			}
		} else if m.transition.target != nextState || supportPower+20 < threshold || !m.transition.deadline.pending(now) {
			// Keep the 20 W tolerance only while waiting for the same direction.
			m.transition = e3dcTransition{}
		}
	}

	if m.state != nextState {
		return e3dcPowerModeIdle, 0
	}
	// Zero watts keeps the current direction until the cooldown expires.
	if m.wantedPower > 0 {
		m.wantedPower = min(maxPower, max(m.wantedPower, minPower))
	}
	power := e3dcPowerValue(m.wantedPower)
	if m.state == controlCharge {
		return e3dcPowerModeSolarCharge, power
	}
	return e3dcPowerModeDischarge, power
}

// reserveReached includes a margin of half a percentage point above the minimum SoC.
func reserveReached(soc, minSoc float64) bool {
	return soc <= minSoc+0.5
}

// e3dcPowerValue clamps the wattage to the non-negative int32 range. The RSCP mode carries the direction.
func e3dcPowerValue(power int64) int32 {
	const maxInt32 = int64(1<<31 - 1)
	if power <= 0 {
		return 0
	}
	if power > maxInt32 {
		return int32(maxInt32)
	}
	return int32(power)
}

// transitionTo starts a delay for a new target and reports when the change takes effect.
// Repeated requests for the same target preserve the original deadline.
func (m *batteryControl) transitionTo(now time.Time, target e3dcControlState) bool {
	if m.transition.target != target {
		m.transition = e3dcTransition{target: target, deadline: e3dcAfter(now, m.supportTimeout)}
	}
	if m.transition.deadline.pending(now) {
		return false
	}
	m.setControlState(target)
	return true
}

// setControlState cancels pending transitions even when reapplying the current state.
func (m *batteryControl) setControlState(state e3dcControlState) {
	m.transition = e3dcTransition{}
	if m.state != state {
		if m.device != nil && m.device.log != nil {
			m.device.log.DEBUG.Printf("e3dc control state from=%s to=%s", m.state, state)
		}
		m.state = state
	}
}

// sendPowerControl serializes commands with connection changes and refreshes unchanged setpoints only when due.
// Recheck the revision after acquiring the connection, releasing modeMu before any I/O.
func (m *batteryControl) sendPowerControl(mode e3dcPowerMode, power int32, now time.Time, revision uint64) error {
	d := m.device
	d.mu.Lock()
	defer d.mu.Unlock()

	if _, current := m.modeSnapshot(); current != revision {
		return errBatteryModeChanged
	}
	if mode != e3dcPowerModeAuto && m.settingsSession != d.session.Load() {
		return errE3dcSessionChanged
	}
	if mode == e3dcPowerModeAuto && !d.remote.active {
		m.lastPowerMode = mode
		m.refresh = e3dcDeadline{}
		return nil
	}
	if d.remote.active && mode != e3dcPowerModeAuto && mode == m.lastPowerMode && power == m.lastPower && m.refresh.pending(now) {
		return nil
	}

	d.log.TRACE.Printf("e3dc power control request mode=%d power=%d", mode, power)
	// Replaying a control command on a new connection could affect a different session.
	send := func(req rscp.Message) ([]rscp.Message, error) {
		if d.closed.Load() {
			return nil, errBatteryModeChanged
		}
		res, err := d.exchange([]rscp.Message{req})
		if err != nil {
			return nil, errors.Join(err, d.reconnect())
		}
		for _, reply := range res {
			d.log.TRACE.Printf("e3dc control response tag=%s type=%s", reply.Tag, reply.DataType)
		}
		return res, nil
	}
	if err := d.remote.setPower(send, mode, power); err != nil {
		m.refresh = e3dcDeadline{}
		return err
	}
	m.lastPowerMode = mode
	m.lastPower = power
	m.refresh = e3dcDeadline{}
	if d.remote.active {
		m.refresh = e3dcAfter(now, e3dcControlRefreshInterval)
	}
	return nil
}

// parseEmergencyPowerReserveSoc validates the emergency reserve as a percentage from 0 to 100.
func parseEmergencyPowerReserveSoc(message rscp.Message) (float64, error) {
	if message.Tag != rscp.SE_EP_RESERVE {
		return 0, fmt.Errorf("invalid e3dc emergency reserve response tag: %s", message.Tag)
	}
	params, err := rscpValue(message, func(v any) ([]rscp.Message, error) {
		params, ok := v.([]rscp.Message)
		if !ok {
			return nil, fmt.Errorf("invalid e3dc emergency reserve response: %T", v)
		}
		return params, nil
	})
	if err != nil {
		return 0, err
	}
	for _, param := range params {
		if param.Tag != rscp.SE_PARAM_EP_RESERVE {
			continue
		}
		reserve, err := rscpValue(param, cast.ToFloat64E)
		if err != nil {
			return 0, fmt.Errorf("invalid e3dc emergency reserve value: %w", err)
		}
		if math.IsNaN(reserve) || math.IsInf(reserve, 0) || reserve < 0 || reserve > 100 {
			return 0, fmt.Errorf("invalid e3dc emergency reserve percentage: %v", reserve)
		}
		return reserve, nil
	}
	return 0, errors.New("missing e3dc emergency reserve percentage")
}
