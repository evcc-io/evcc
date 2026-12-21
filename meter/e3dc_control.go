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
	e3dcControlRefreshInterval = 4 * time.Second
)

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
	controlDelay
)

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
	case controlDelay:
		return "DELAY"
	default:
		return "UNKNOWN"
	}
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
	modeResult   chan error
	modeWake     chan struct{}

	state e3dcControlState

	stateSince          time.Time
	belowThresholdSince time.Time
	wantedPower         int64
	minSoc              float64
	maxSoc              float64
	maxCharge           uint32
	maxDischarge        uint32
	maxGridPower        int64
	minFeedInPower      int64
	supportTimeout      time.Duration
	powerLimits         func() (float64, float64, error)
	dischargeLimit      uint32

	lastPowerMode e3dcPowerMode
	lastPower     int32
	lastPowerSent time.Time

	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
	stopErr  error
}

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
		device:         m,
		mode:           api.BatteryNormal,
		modeWake:       make(chan struct{}, 1),
		minSoc:         minSoc,
		maxSoc:         maxSoc,
		maxGridPower:   maxGridPower,
		minFeedInPower: minFeedInPower,
		supportTimeout: supportTimeout,
		powerLimits:    batteryPowerLimits,
		dischargeLimit: m.dischargeLimit,
		stop:           make(chan struct{}),
		done:           make(chan struct{}),
	}
	m.control = control
	go control.run()
	return nil
}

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

func effectivePowerLimit(externalLimit uint32, templateLimit float64) (uint32, error) {
	if math.IsNaN(templateLimit) || math.IsInf(templateLimit, 0) || templateLimit < 0 {
		return 0, fmt.Errorf("must be a finite non-negative value, got %v", templateLimit)
	}
	if templateLimit == 0 || templateLimit >= float64(externalLimit) {
		return externalLimit, nil
	}
	return uint32(templateLimit), nil
}

func (m *batteryControl) run() {
	var ticker *time.Ticker
	var tick <-chan time.Time
	defer func() {
		m.modeMu.Lock()
		result := m.modeResult
		m.modeResult = nil
		m.modeMu.Unlock()
		if result != nil {
			result <- errors.New("battery controller stopped")
		}
		close(m.done)
		if ticker != nil {
			ticker.Stop()
		}
	}()

	initialized := false
	if err := m.sendPowerControl(e3dcPowerModeAuto, 0, time.Now(), true); err != nil {
		m.device.log.ERROR.Printf("control initialization power mode auto: %v", err)
	}
	for {
		if !initialized {
			_, revision := m.modeSnapshot()
			if err := m.loadSettings(); err != nil {
				m.device.log.ERROR.Printf("control initialization settings: %v", err)
				m.completeMode(revision, err)
			} else {
				initialized = true
			}
		}

		if initialized {
			_, revision := m.modeSnapshot()
			cycleErr := m.cycle(time.Now(), revision)
			if errors.Is(cycleErr, errBatteryModeChanged) {
				continue
			}
			_, currentRevision := m.modeSnapshot()
			if currentRevision != revision {
				continue
			}
			if cycleErr != nil {
				// Keep the last setpoint on errors; E3/DC returns to automatic control if updates stop.
				m.device.log.ERROR.Printf("control cycle: %v", cycleErr)
			}
			m.completeMode(revision, cycleErr)

			mode, _ := m.modeSnapshot()
			if mode == api.BatteryNormal && m.lastPowerMode == e3dcPowerModeAuto {
				if ticker != nil {
					ticker.Stop()
					ticker = nil
					tick = nil
				}
			} else if ticker == nil {
				ticker = time.NewTicker(e3dcControlInterval)
				tick = ticker.C
			}
		} else if ticker == nil {
			ticker = time.NewTicker(e3dcControlRefreshInterval)
			tick = ticker.C
		}

		select {
		case <-m.modeWake:
		case <-tick:
		case <-m.stop:
			return
		}
	}
}

func (m *batteryControl) setMode(mode api.BatteryMode) error {
	result := make(chan error, 1)

	m.modeMu.Lock()
	select {
	case <-m.stop:
		m.modeMu.Unlock()
		return errors.New("battery controller is stopped")
	default:
	}
	if m.modeResult != nil {
		m.modeResult <- errors.New("battery mode request superseded")
	}
	m.mode = mode
	m.modeRevision++
	m.modeResult = result
	m.modeMu.Unlock()
	m.wake()

	return <-result
}

func (m *batteryControl) modeSnapshot() (api.BatteryMode, uint64) {
	m.modeMu.Lock()
	defer m.modeMu.Unlock()
	return m.mode, m.modeRevision
}

func (m *batteryControl) wake() {
	select {
	case m.modeWake <- struct{}{}:
	default:
	}
}

func (m *batteryControl) completeMode(revision uint64, err error) {
	m.modeMu.Lock()
	if revision != m.modeRevision {
		m.modeMu.Unlock()
		return
	}
	result := m.modeResult
	m.modeResult = nil
	if result != nil && err != nil {
		m.mode = api.BatteryNormal
		m.modeRevision++
	}
	m.modeMu.Unlock()

	if result != nil {
		result <- err
		if err != nil {
			m.wake()
		}
	}
}

func (m *batteryControl) stopAndReset() error {
	m.stopOnce.Do(func() {
		m.modeMu.Lock()
		close(m.stop)
		m.modeMu.Unlock()
		<-m.done
		m.stopErr = m.sendPowerControl(e3dcPowerModeAuto, 0, time.Now(), true)
	})
	return m.stopErr
}

func (m *batteryControl) cycle(now time.Time, revision uint64) error {
	mode, currentRevision := m.modeSnapshot()
	if currentRevision != revision {
		return errBatteryModeChanged
	}
	if mode == api.BatteryNormal {
		powerMode, power, _ := m.targetPowerForMode(now, mode, noEmergency, e3dcControlInputs{})
		m.device.log.TRACE.Printf("e3dc control disabled by battery mode=%s", mode)
		return m.sendPowerControlForMode(powerMode, power, now, false, revision)
	}

	readings, err := m.device.controlReadings()
	if err != nil {
		return err
	}

	mode, currentRevision = m.modeSnapshot()
	if currentRevision != revision {
		return errBatteryModeChanged
	}

	status, err := parseEmergencyPowerStatus(readings[0])
	if err != nil {
		return err
	}

	if !isNoEmergency(status) {
		powerMode, power, _ := m.targetPowerForMode(now, mode, status, e3dcControlInputs{})
		m.device.log.TRACE.Printf("e3dc control disabled by emergency mode status=%d", status)
		return m.sendPowerControlForMode(powerMode, power, now, false, revision)
	}

	m.device.log.TRACE.Printf("e3dc control inputs emergencyStatusRaw=%v batterySocRaw=%v gridPowerRaw=%v",
		readings[0].Value, readings[1].Value, readings[2].Value)

	var inputs e3dcControlInputs
	inputs, err = parseE3dcControlInputs(readings[1:])
	if err != nil {
		return err
	}

	powerMode, power, err := m.targetPowerForMode(now, mode, status, inputs)
	if err != nil {
		return err
	}

	inputsLog := fmt.Sprintf(" batterySoc=%.1f gridPower=%d", inputs.batterySoc, inputs.gridPower)
	m.device.log.TRACE.Printf("e3dc control decision batteryMode=%s emergencyStatus=%d controlState=%s powerMode=%d power=%d wantedPower=%d%s",
		mode, status, m.state, powerMode, power, m.wantedPower, inputsLog)

	return m.sendPowerControlForMode(powerMode, power, now, false, revision)
}

func (m *batteryControl) loadSettings() error {
	m.device.mu.Lock()
	reserveSoc, deviceMaxCharge, deviceMaxDischarge, err := m.device.controlSettings()
	m.device.mu.Unlock()
	if err != nil {
		return err
	}

	maxCharge, maxDischarge, err := effectiveBatteryPowerLimits(deviceMaxCharge, deviceMaxDischarge, m.powerLimits, m.dischargeLimit)
	if err != nil {
		return err
	}

	m.device.log.TRACE.Printf("e3dc effective control power limits charge=%dW discharge=%dW",
		maxCharge, maxDischarge)

	minSoc := max(m.minSoc, reserveSoc)
	if minSoc > m.maxSoc {
		return fmt.Errorf("effective minimum battery soc %.1f%% exceeds maximum %.1f%%", minSoc, m.maxSoc)
	}

	m.minSoc = minSoc
	m.maxCharge = maxCharge
	m.maxDischarge = maxDischarge
	return nil
}

func (m *E3dc) controlReadings() ([]rscp.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	readings, err := m.retryMessages([]rscp.Message{
		*rscp.NewMessage(rscp.EMS_REQ_EMERGENCY_POWER_STATUS, nil),
		*rscp.NewMessage(rscp.EMS_REQ_BAT_SOC, nil),
		*rscp.NewMessage(rscp.EMS_REQ_POWER_GRID, nil),
	})
	if err != nil {
		return nil, err
	}
	if len(readings) != 3 {
		return nil, fmt.Errorf("invalid e3dc control reading count: %d", len(readings))
	}
	return readings, nil
}

func isNoEmergency(status e3dcEmergencyStates) bool {
	return status != activeEmergency && status != emergencySwitchInIslandState
}

func parseEmergencyPowerStatus(message rscp.Message) (e3dcEmergencyStates, error) {
	return rscpValue(message, func(v any) (e3dcEmergencyStates, error) {
		status, ok := v.(uint8)
		if !ok {
			return 0, fmt.Errorf("invalid emergency power status: %T", v)
		}
		return e3dcEmergencyStates(status), nil
	})
}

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

func (m *batteryControl) targetPowerForMode(now time.Time, mode api.BatteryMode, emergencyStatus e3dcEmergencyStates, inputs e3dcControlInputs) (e3dcPowerMode, int32, error) {
	if mode == api.BatteryNormal || !isNoEmergency(emergencyStatus) {
		m.setControlState(controlAutomatic, now)
		m.wantedPower = 0
		return e3dcPowerModeAuto, 0, nil
	}

	if reserveReached(inputs.batterySoc, m.minSoc) && mode == api.BatteryHoldCharge {
		m.setControlState(controlIdle, now)
		m.wantedPower = 0
		return e3dcPowerModeIdle, 0, nil
	}

	switch mode {
	case api.BatteryHoldDischarge:
		if inputs.batterySoc >= m.maxSoc {
			m.setControlState(controlIdle, now)
			m.wantedPower = 0
			return e3dcPowerModeIdle, 0, nil
		}
		powerMode, power := m.holdPower(now, mode, inputs)
		return powerMode, power, nil
	case api.BatteryCharge:
		m.belowThresholdSince = time.Time{}
		if inputs.batterySoc < m.maxSoc {
			m.setControlState(controlCharge, now)
			return e3dcPowerModeGridCharge, e3dcPowerValue(int64(m.maxCharge)), nil
		}
		m.setControlState(controlIdle, now)
		return e3dcPowerModeIdle, 0, nil
	case api.BatteryHoldCharge:
		powerMode, power := m.holdPower(now, mode, inputs)
		return powerMode, power, nil
	default:
		return 0, 0, errInvalidBatteryMode(mode)
	}
}

func (m *batteryControl) holdPower(now time.Time, mode api.BatteryMode, inputs e3dcControlInputs) (e3dcPowerMode, int32) {
	nextState := controlDischarge
	maxPower := int64(m.maxDischarge)
	supportPower := inputs.gridPower
	threshold := m.maxGridPower
	if mode == api.BatteryHoldDischarge {
		nextState = controlCharge
		maxPower = int64(m.maxCharge)
		supportPower = -inputs.gridPower
		threshold = m.minFeedInPower
	}

	switch m.state {
	case nextState:
		m.wantedPower = max(0, min(m.wantedPower+supportPower/2, maxPower))
		if m.wantedPower > threshold {
			m.belowThresholdSince = time.Time{}
			break
		}
		if m.belowThresholdSince.IsZero() {
			m.belowThresholdSince = now
		}
		if now.Sub(m.belowThresholdSince) >= m.supportTimeout {
			m.wantedPower = 0
			m.setControlState(controlIdle, now)
		}
	case controlDelay:
		if supportPower+20 < threshold {
			m.wantedPower = 0
			m.setControlState(controlIdle, now)
		} else if now.Sub(m.stateSince) >= m.supportTimeout {
			if supportPower > threshold {
				m.wantedPower = min(int64(math.Round(float64(supportPower)*0.75)), maxPower)
				m.setControlState(nextState, now)
			} else {
				m.wantedPower = 0
				m.setControlState(controlIdle, now)
			}
		}
	default:
		if supportPower > threshold {
			m.wantedPower = 0
			m.setControlState(controlDelay, now)
		} else {
			m.wantedPower = 0
			m.setControlState(controlIdle, now)
		}
	}

	// idle or delay
	if m.state != nextState {
		return e3dcPowerModeIdle, 0
	}
	power := e3dcPowerValue(m.wantedPower)
	if power <= 0 {
		// Keep feedback active during cooldown even when no power is needed.
		return e3dcPowerModeIdle, 0
	}
	if m.state == controlCharge {
		return e3dcPowerModeSolarCharge, power
	}
	return e3dcPowerModeDischarge, power
}

func reserveReached(soc, minSoc float64) bool {
	return soc <= minSoc+0.5
}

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

func (m *batteryControl) setControlState(state e3dcControlState, now time.Time) {
	if m.state != state {
		if m.device != nil && m.device.log != nil {
			m.device.log.DEBUG.Printf("e3dc control state from=%s to=%s", m.state, state)
		}
		m.state = state
		m.stateSince = now
		m.belowThresholdSince = time.Time{}
	}
}

func (m *batteryControl) sendPowerControl(mode e3dcPowerMode, power int32, now time.Time, force bool) error {
	if !force && mode == m.lastPowerMode && power == m.lastPower {
		if mode == e3dcPowerModeAuto || now.Sub(m.lastPowerSent) < e3dcControlRefreshInterval {
			m.device.log.TRACE.Printf("e3dc power control unchanged mode=%d power=%d", mode, power)
			return nil
		}
	}

	m.device.log.TRACE.Printf("e3dc power control request mode=%d power=%d", mode, power)

	request := *rscp.NewMessage(rscp.EMS_REQ_SET_POWER, []rscp.Message{
		*rscp.NewMessage(rscp.EMS_REQ_SET_POWER_MODE, uint8(mode)),
		*rscp.NewMessage(rscp.EMS_REQ_SET_POWER_VALUE, power),
	})
	m.device.mu.Lock()
	response, err := m.device.retryMessage(request)
	if err == nil {
		m.device.log.TRACE.Printf("e3dc power control response tag=%s value=%v", response.Tag, response.Value)
		err = rscpError(*response)
	}
	m.device.mu.Unlock()
	if err != nil {
		return err
	}
	m.lastPowerMode = mode
	m.lastPower = power
	m.lastPowerSent = now
	return nil
}

func (m *batteryControl) sendPowerControlForMode(mode e3dcPowerMode, power int32, now time.Time, force bool, revision uint64) error {
	m.modeMu.Lock()
	defer m.modeMu.Unlock()
	if revision != m.modeRevision {
		return errBatteryModeChanged
	}
	return m.sendPowerControl(mode, power, now, force)
}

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
		reserve, err := cast.ToFloat64E(param.Value)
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
