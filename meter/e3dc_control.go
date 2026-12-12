package meter

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/spali/go-rscp/rscp"
	"github.com/spf13/cast"
)

const (
	e3dcControlInterval        = time.Second
	e3dcControlRefreshInterval = 4 * time.Second
	noEmergency                = uint8(2)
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
	mode   api.BatteryMode
	state  e3dcControlState

	stateSince     time.Time
	wantedPower    int64
	minSoc         float64
	maxSoc         float64
	maxCharge      uint32
	maxDischarge   uint32
	maxGridPower   int64
	minFeedInPower int64
	supportTimeout time.Duration

	lastPowerMode e3dcPowerMode
	lastPower     int32
	lastPowerSent time.Time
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

	m.mu.Lock()
	reserveSoc, err := m.controlSettings()
	systemMaxCharge, systemMaxDischarge := m.maxCharge, m.maxDischarge
	m.mu.Unlock()
	if err != nil {
		return err
	}

	effectiveMaxCharge, effectiveMaxDischarge, err := effectiveBatteryPowerLimits(systemMaxCharge, systemMaxDischarge, batteryPowerLimits, m.dischargeLimit)
	if err != nil {
		return err
	}

	minSoc = max(minSoc, reserveSoc)
	if minSoc > maxSoc {
		return fmt.Errorf("effective minimum battery soc %.1f%% exceeds maximum %.1f%%", minSoc, maxSoc)
	}

	control := &batteryControl{
		device:         m,
		mode:           api.BatteryNormal,
		minSoc:         minSoc,
		maxSoc:         maxSoc,
		maxCharge:      effectiveMaxCharge,
		maxDischarge:   effectiveMaxDischarge,
		maxGridPower:   maxGridPower,
		minFeedInPower: minFeedInPower,
		supportTimeout: supportTimeout,
		lastPowerMode:  e3dcPowerModeAuto,
		lastPowerSent:  time.Now(),
	}
	go control.run()
	return nil
}

func effectiveBatteryPowerLimits(systemMaxCharge, systemMaxDischarge uint32, templateLimits func() (float64, float64, error), dischargeLimit uint32) (uint32, uint32, error) {
	effectiveMaxCharge, effectiveMaxDischarge := systemMaxCharge, systemMaxDischarge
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

func effectivePowerLimit(systemLimit uint32, templateLimit float64) (uint32, error) {
	if math.IsNaN(templateLimit) || math.IsInf(templateLimit, 0) || templateLimit < 0 {
		return 0, fmt.Errorf("must be a finite non-negative value, got %v", templateLimit)
	}
	if templateLimit == 0 || templateLimit >= float64(systemLimit) {
		return systemLimit, nil
	}
	return uint32(templateLimit), nil
}

func (m *batteryControl) run() {
	var ticker *time.Ticker
	var tick <-chan time.Time
	defer func() {
		if ticker != nil {
			ticker.Stop()
		}
	}()

	for {
		m.applyPendingMode()
		if err := m.cycle(time.Now()); err != nil {
			// Keep the last setpoint on errors; E3/DC returns to automatic control if updates stop.
			m.device.log.ERROR.Printf("control cycle: %v", err)
		}

		if m.mode == api.BatteryNormal && m.lastPowerMode == e3dcPowerModeAuto {
			if ticker != nil {
				ticker.Stop()
				ticker = nil
				tick = nil
			}
		} else if ticker == nil {
			ticker = time.NewTicker(e3dcControlInterval)
			tick = ticker.C
		}

		select {
		case mode := <-m.device.modeUpdates:
			m.mode = mode
		case <-tick:
		}
	}
}

func (m *batteryControl) applyPendingMode() {
	m.device.modeMu.Lock()
	defer m.device.modeMu.Unlock()
	for {
		select {
		case mode := <-m.device.modeUpdates:
			m.mode = mode
		default:
			return
		}
	}
}

func (m *batteryControl) cycle(now time.Time) error {
	if m.mode == api.BatteryNormal {
		return m.sendPowerControl(e3dcPowerModeAuto, 0, now)
	}

	readings, err := m.device.controlReadings()
	if err != nil {
		return err
	}
	m.device.log.TRACE.Printf("e3dc control inputs emergencyStatusRaw=%v batterySocRaw=%v gridPowerRaw=%v",
		readings[0].Value, readings[1].Value, readings[2].Value)

	m.applyPendingMode()
	if m.mode == api.BatteryNormal {
		return m.sendPowerControl(e3dcPowerModeAuto, 0, now)
	}

	status, err := parseEmergencyPowerStatus(readings[0])
	if err != nil {
		return err
	}

	var inputs e3dcControlInputs
	if status == noEmergency && m.mode != api.BatteryNormal {
		inputs, err = parseE3dcControlInputs(readings[1:])
		if err != nil {
			return err
		}
	}

	powerMode, power, err := m.targetPowerWithStatus(now, status, inputs)
	if err != nil {
		return err
	}

	inputsLog := ""
	if status == noEmergency {
		inputsLog = fmt.Sprintf(" batterySoc=%.1f gridPower=%d", inputs.batterySoc, inputs.gridPower)
	}
	m.device.log.TRACE.Printf("e3dc control decision batteryMode=%s emergencyStatus=%d controlState=%s powerMode=%d power=%d wantedPower=%d%s",
		m.mode, status, m.state, powerMode, power, m.wantedPower, inputsLog)

	return m.sendPowerControl(powerMode, power, now)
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

func parseEmergencyPowerStatus(message rscp.Message) (uint8, error) {
	return rscpValue(message, func(v any) (uint8, error) {
		status, ok := v.(uint8)
		if !ok {
			return 0, fmt.Errorf("invalid emergency power status: %T", v)
		}
		return status, nil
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

func (m *batteryControl) targetPowerWithStatus(now time.Time, emergencyStatus uint8, inputs e3dcControlInputs) (e3dcPowerMode, int32, error) {
	if m.mode == api.BatteryNormal || emergencyStatus != noEmergency {
		m.setControlState(controlAutomatic, now)
		m.wantedPower = 0
		return e3dcPowerModeAuto, 0, nil
	}

	if reserveReached(inputs.batterySoc, m.minSoc) && m.mode == api.BatteryHoldCharge {
		m.setControlState(controlIdle, now)
		m.wantedPower = 0
		return e3dcPowerModeIdle, 0, nil
	}

	switch m.mode {
	case api.BatteryHoldDischarge:
		if inputs.batterySoc >= m.maxSoc {
			m.setControlState(controlIdle, now)
			m.wantedPower = 0
			return e3dcPowerModeIdle, 0, nil
		}
		mode, power := m.holdPower(now, inputs)
		return mode, power, nil
	case api.BatteryCharge:
		if inputs.batterySoc < m.maxSoc {
			m.setControlState(controlCharge, now)
			return e3dcPowerModeGridCharge, e3dcPowerValue(int64(m.maxCharge)), nil
		}
		m.setControlState(controlIdle, now)
		return e3dcPowerModeIdle, 0, nil
	case api.BatteryHoldCharge:
		mode, power := m.holdPower(now, inputs)
		return mode, power, nil
	default:
		return 0, 0, errInvalidBatteryMode(m.mode)
	}
}

func (m *batteryControl) holdPower(now time.Time, inputs e3dcControlInputs) (e3dcPowerMode, int32) {
	nextState := controlDischarge
	maxPower := int64(m.maxDischarge)
	supportPower := inputs.gridPower
	threshold := m.maxGridPower
	if m.mode == api.BatteryHoldDischarge {
		nextState = controlCharge
		maxPower = int64(m.maxCharge)
		supportPower = -inputs.gridPower
		threshold = m.minFeedInPower
	}

	switch m.state {
	case nextState:
		m.wantedPower = min(m.wantedPower+supportPower/2, maxPower)
		if m.wantedPower <= threshold {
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
		m.wantedPower = 0
		m.setControlState(controlIdle, now)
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
	}
}

func (m *batteryControl) sendPowerControl(mode e3dcPowerMode, power int32, now time.Time) error {
	if mode == m.lastPowerMode && power == m.lastPower {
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
