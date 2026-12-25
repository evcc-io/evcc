package meter

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/cmd/shutdown"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/spali/go-rscp/rscp"
	"github.com/spf13/cast"
)

type e3dcClient interface {
	SendMultiple([]rscp.Message) ([]rscp.Message, error)
	Disconnect() error
}

// E3dc exposes one meter role over RSCP and manages its connection and optional battery controller.
type E3dc struct {
	implement.Caps
	log            *util.Logger
	mu             sync.Mutex
	control        *batteryControl
	remote         e3dcRemoteControl
	dischargeLimit uint32
	externalPower  bool            // whether to include power of external sources
	usage          templates.Usage // TODO check if we really want to depend on templates
	conn           e3dcClient
	newClient      func() (e3dcClient, error)
	session        atomic.Uint64
	closed         atomic.Bool
	closeOnce      sync.Once
	closeErr       error
	unregister     func()
}

// init registers the e3dc-rscp meter type for configuration and templates.
func init() {
	registry.Add("e3dc-rscp", NewE3dcFromConfig)
}

// NewE3dcFromConfig applies the battery control defaults and builds the RSCP connection settings.
func NewE3dcFromConfig(other map[string]any) (api.Meter, error) {
	cc := struct {
		batteryCapacity    `mapstructure:",squash"`
		batteryPowerLimits `mapstructure:",squash"`
		batterySocLimits   `mapstructure:",squash"`
		pvMaxACPower       `mapstructure:",squash"`
		Usage              templates.Usage
		Uri                string
		User               string
		Password           string
		Key                string
		ExternalPower      bool
		DischargeLimit     uint32
		MaxGridPower       int64         `validate:"gte=0"`
		MinFeedInPower     int64         `validate:"gte=0"`
		SupportTimeout     time.Duration `validate:"gte=0"`
		Timeout            time.Duration
	}{
		Timeout:        request.Timeout,
		MaxGridPower:   100,
		MinFeedInPower: 200,
		SupportTimeout: 20 * time.Second,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	host, port_, err := net.SplitHostPort(util.DefaultPort(cc.Uri, 5033))
	if err != nil {
		return nil, err
	}

	port, err := strconv.Atoi(port_)
	if err != nil {
		return nil, fmt.Errorf("invalid port: %w", err)
	}

	cfg := rscp.ClientConfig{
		Address:           host,
		Port:              uint16(port),
		Username:          cc.User,
		Password:          cc.Password,
		Key:               cc.Key,
		ConnectionTimeout: cc.Timeout,
		SendTimeout:       cc.Timeout,
		ReceiveTimeout:    cc.Timeout,
	}

	return NewE3dc(cfg, cc.Usage, cc.DischargeLimit, cc.MaxGridPower, cc.MinFeedInPower, cc.SupportTimeout, cc.ExternalPower, cc.batteryCapacity.Decorator(), cc.pvMaxACPower.Decorator(), cc.batterySocLimits.Decorator(), cc.batteryPowerLimits.Decorator())
}

var e3dcOnce sync.Once

// NewE3dc creates a grid, PV or battery meter. Only battery meters start a control loop.
func NewE3dc(cfg rscp.ClientConfig, usage templates.Usage, dischargeLimit uint32, maxGridPower, minFeedInPower int64, supportTimeout time.Duration, externalPower bool, capacity func() (float64, error), maxacpower func() float64, batterySocLimits, batteryPowerLimits func() (float64, float64, error)) (api.Meter, error) {
	log := util.NewLogger("e3dc")
	e3dcOnce.Do(func() {
		util.RouteLogrus(rscp.Log, log)
	})

	conn, err := rscp.NewClient(cfg)
	if err != nil {
		return nil, err
	}

	m := &E3dc{
		Caps:           implement.New(),
		log:            log,
		usage:          usage,
		conn:           conn,
		externalPower:  externalPower,
		dischargeLimit: dischargeLimit,
	}

	m.newClient = func() (e3dcClient, error) { return rscp.NewClient(cfg) }

	implement.May(m, implement.BatterySocLimiter(batterySocLimits))
	implement.May(m, implement.BatteryPowerLimiter(batteryPowerLimits))
	implement.May(m, implement.MaxACPowerGetter(maxacpower))

	if usage == templates.UsageBattery {
		implement.May(m, implement.BatteryCapacity(capacity))
		implement.Has(m, implement.Battery(m.batterySoc))
		implement.Has(m, implement.BatteryController(m.getBatteryModes, m.setBatteryMode))
		if err := m.startControl(batterySocLimits, batteryPowerLimits, maxGridPower, minFeedInPower, supportTimeout); err != nil {
			m.conn.Disconnect()
			return nil, err
		}
	}

	m.unregister = shutdown.Register(func() {
		if err := m.Close(); err != nil {
			m.log.ERROR.Printf("shutdown: %v", err)
		}
	})

	return m, nil
}

// reconnect invalidates ownership and cached limits even if a repeated read succeeds.
func (m *E3dc) reconnect() error {
	m.remote = e3dcRemoteControl{}
	m.session.Add(1)
	if m.closed.Load() {
		return net.ErrClosed
	}
	conn, err := m.newClient()
	if err != nil {
		return err
	}
	err = m.conn.Disconnect()
	m.conn = conn
	return err
}

// exchange confines decoder panics on malformed frames to the RSCP call.
func (m *E3dc) exchange(msgs []rscp.Message) (res []rscp.Message, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("invalid e3dc response: RSCP decoder panic")
		}
	}()
	return m.conn.SendMultiple(msgs)
}

// retryMessage checks the response count before indexing even for single requests.
func (m *E3dc) retryMessage(msg rscp.Message, expected rscp.Tag) (*rscp.Message, error) {
	res, err := m.retryMessages([]rscp.Message{msg}, expected)
	if err != nil {
		return nil, err
	}
	return &res[0], nil
}

// retryMessages retries a read once and verifies the replies before callers use positional values.
// The caller holds m.mu throughout the exchange.
func (m *E3dc) retryMessages(msgs []rscp.Message, expected ...rscp.Tag) ([]rscp.Message, error) {
	if m.closed.Load() {
		return nil, net.ErrClosed
	}
	result, err := m.exchange(msgs)
	if err != nil {
		if retryErr := m.reconnect(); retryErr != nil {
			return nil, errors.Join(err, retryErr)
		}
		if m.closed.Load() {
			return nil, net.ErrClosed
		}
		result, err = m.exchange(msgs)
		if err != nil {
			return nil, err
		}
	}
	if len(result) != len(expected) {
		return nil, fmt.Errorf("e3dc: expected %d replies, got %d", len(expected), len(result))
	}
	for i, tag := range expected {
		if result[i].Tag != tag {
			return nil, fmt.Errorf("e3dc: expected %s, got %s", tag, result[i].Tag)
		}
	}
	return result, nil
}

// CurrentPower returns watts for the configured meter role and reverses the RSCP battery power sign.
func (m *E3dc) CurrentPower() (float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	switch m.usage {
	case templates.UsageGrid:
		res, err := m.retryMessage(*rscp.NewMessage(rscp.EMS_REQ_POWER_GRID, nil), rscp.EMS_POWER_GRID)
		if err != nil {
			return 0, err
		}
		return rscpValue(*res, cast.ToFloat64E)

	case templates.UsagePV:
		res, err := m.retryMessages([]rscp.Message{
			*rscp.NewMessage(rscp.EMS_REQ_POWER_PV, nil),
			*rscp.NewMessage(rscp.EMS_REQ_POWER_ADD, nil),
		}, rscp.EMS_POWER_PV, rscp.EMS_POWER_ADD)
		if err != nil {
			return 0, err
		}

		values, err := rscpValues(res, cast.ToFloat64E)
		if err != nil {
			return 0, err
		}

		if m.externalPower {
			return values[0] - values[1], nil
		}

		return values[0], nil

	case templates.UsageBattery:
		res, err := m.retryMessage(*rscp.NewMessage(rscp.EMS_REQ_POWER_BAT, nil), rscp.EMS_POWER_BAT)
		if err != nil {
			return 0, err
		}
		pwr, err := rscpValue(*res, cast.ToFloat64E)
		if err != nil {
			return 0, err
		}

		return -pwr, nil

	default:
		return 0, api.ErrNotAvailable
	}
}

// batterySoc reads the battery state of charge as a percentage.
func (m *E3dc) batterySoc() (float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	res, err := m.retryMessage(*rscp.NewMessage(rscp.EMS_REQ_BAT_SOC, nil), rscp.EMS_BAT_SOC)
	if err != nil {
		return 0, err
	}

	return rscpValue(*res, cast.ToFloat64E)
}

// getBatteryModes lists the modes that the controller can translate into RSCP commands.
func (m *E3dc) getBatteryModes() []api.BatteryMode {
	return []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge, api.BatteryHoldCharge}
}

// setBatteryMode accepts a valid mode for asynchronous application by the controller.
func (m *E3dc) setBatteryMode(mode api.BatteryMode) error {
	switch mode {
	case api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge, api.BatteryHoldCharge:
	default:
		return errInvalidBatteryMode(mode)
	}

	if m.control == nil {
		return errors.New("battery controller is not running")
	}
	return m.control.setMode(mode)
}

// Leave time for the other shutdown hooks within evcc's minimum five-second shutdown window.
const e3dcShutdownTimeout = 4 * time.Second

// Close stops new work immediately and bounds the wait for any in-flight RSCP call.
func (m *E3dc) Close() error {
	m.closeOnce.Do(func() {
		m.closed.Store(true)
		if m.unregister != nil {
			m.unregister()
		}
		if m.control != nil {
			m.control.stopControl()
		}

		ctx, cancel := context.WithTimeout(context.Background(), e3dcShutdownTimeout)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- m.shutdown(ctx) }()
		select {
		case m.closeErr = <-done:
		case <-ctx.Done():
			m.closeErr = fmt.Errorf("e3dc shutdown: %w", ctx.Err())
		}
	})
	return m.closeErr
}

// shutdown keeps exclusive access until disconnect. go-rscp cannot cancel a running exchange.
func (m *E3dc) shutdown(ctx context.Context) error {
	if m.control != nil {
		<-m.control.done
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	send := func(req rscp.Message) ([]rscp.Message, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if req.Tag == rscp.EMS_REQ_REMOTE_CONTROL_STATUS {
			return nil, net.ErrClosed
		}
		res, err := m.exchange([]rscp.Message{req})
		if err != nil {
			m.remote.active = false
		}
		return res, err
	}
	err := m.remote.setPower(send, e3dcPowerModeAuto, 0)
	// Retry only the release, and only while this session still owns control.
	if err != nil && m.remote.active && ctx.Err() == nil {
		err = m.remote.release(send)
	}
	return errors.Join(err, m.conn.Disconnect())
}

// controlSettings reads the emergency reserve and battery limits while the caller holds m.mu.
// Manual limits allow control to start even if the device cannot supply system specifications.
func (m *E3dc) controlSettings() (float64, e3dcPowerSettings, error) {
	readings, err := m.retryMessages([]rscp.Message{
		*rscp.NewMessage(rscp.SE_REQ_EP_RESERVE, nil),
		*rscp.NewMessage(rscp.EMS_REQ_GET_POWER_SETTINGS, nil),
	}, rscp.SE_EP_RESERVE, rscp.EMS_GET_POWER_SETTINGS)
	if err != nil {
		return 0, e3dcPowerSettings{}, err
	}
	reserveSoc, err := parseEmergencyPowerReserveSoc(readings[0])
	if err != nil {
		return 0, e3dcPowerSettings{}, err
	}
	settings, err := parseE3dcPowerSettings(readings[1])
	if err != nil {
		return 0, e3dcPowerSettings{}, err
	}
	specs, err := m.retryMessage(*rscp.NewMessage(rscp.EMS_REQ_GET_SYS_SPECS, nil), rscp.EMS_GET_SYS_SPECS)
	if err == nil {
		err = settings.applySpecs(*specs)
	}
	if err != nil {
		if !settings.powerLimitsUsed {
			return 0, e3dcPowerSettings{}, err
		}
		m.log.DEBUG.Printf("e3dc recommended battery power limits unavailable: %v", err)
	}
	return reserveSoc, settings, nil
}

type e3dcPowerSettings struct {
	powerLimitsUsed         bool
	maxCharge, maxDischarge uint32
	minCharge, minDischarge uint32
}

// applySpecs reads the recommended minimums and uses the device maxima when manual limits are disabled.
func (s *e3dcPowerSettings) applySpecs(response rscp.Message) error {
	if err := rscpError(response); err != nil {
		return err
	}
	specs, ok := response.Value.([]rscp.Message)
	if response.Tag != rscp.EMS_GET_SYS_SPECS || !ok {
		return errors.New("invalid e3dc system specifications")
	}
	for _, spec := range specs {
		if spec.Tag != rscp.EMS_SYS_SPEC {
			continue
		}
		var name string
		var value rscp.Message
		fields, _ := spec.Value.([]rscp.Message)
		for _, field := range fields {
			switch field.Tag {
			case rscp.EMS_SYS_SPEC_NAME:
				name, _ = field.Value.(string)
			case rscp.EMS_SYS_SPEC_VALUE_INT:
				value = field
			}
		}
		if value.DataType != rscp.Int32 && value.DataType != rscp.Uint32 {
			continue
		}
		limit, err := parseE3dcPowerLimit(value)
		if err != nil {
			continue
		}
		switch name {
		case "recommendedMinChargeLimit":
			s.minCharge = limit
		case "recommendedMinDischargeLimit":
			s.minDischarge = limit
		case "maxBatChargePower":
			if !s.powerLimitsUsed {
				s.maxCharge = limit
			}
		case "maxBatDischargPower", "maxBatDischargePower":
			if !s.powerLimitsUsed {
				s.maxDischarge = limit
			}
		}
	}
	if !s.powerLimitsUsed && (s.maxCharge == 0 || s.maxDischarge == 0) {
		return errors.New("missing battery power limits in sys specs")
	}
	return nil
}

// parseE3dcPowerSettings requires both charge and discharge limits when manual limits are enabled.
func parseE3dcPowerSettings(message rscp.Message) (e3dcPowerSettings, error) {
	if message.Tag != rscp.EMS_GET_POWER_SETTINGS {
		return e3dcPowerSettings{}, fmt.Errorf("invalid e3dc power settings response tag: %s", message.Tag)
	}

	settings, err := rscpValue(message, func(v any) ([]rscp.Message, error) {
		settings, ok := v.([]rscp.Message)
		if !ok {
			return nil, fmt.Errorf("invalid e3dc power settings: %T", v)
		}
		return settings, nil
	})
	if err != nil {
		return e3dcPowerSettings{}, err
	}

	var result e3dcPowerSettings
	var hasPowerLimitsUsed bool
	var maxChargeSetting, maxDischargeSetting rscp.Message
	var hasMaxCharge, hasMaxDischarge bool
	for _, setting := range settings {
		switch setting.Tag {
		case rscp.EMS_POWER_LIMITS_USED:
			result.powerLimitsUsed, err = rscpValue(setting, cast.ToBoolE)
			if err != nil {
				return e3dcPowerSettings{}, fmt.Errorf("parse e3dc power limits used: %w", err)
			}
			hasPowerLimitsUsed = true
		case rscp.EMS_MAX_CHARGE_POWER:
			maxChargeSetting = setting
			hasMaxCharge = true
		case rscp.EMS_MAX_DISCHARGE_POWER:
			maxDischargeSetting = setting
			hasMaxDischarge = true
		}
	}
	if !hasPowerLimitsUsed {
		return e3dcPowerSettings{}, errors.New("missing EMS_POWER_LIMITS_USED in e3dc power settings")
	}
	if !result.powerLimitsUsed {
		return result, nil
	}
	if !hasMaxCharge || !hasMaxDischarge {
		return e3dcPowerSettings{}, errors.New("missing manual battery power limits in e3dc power settings")
	}

	result.maxCharge, err = parseE3dcPowerLimit(maxChargeSetting)
	if err != nil {
		return e3dcPowerSettings{}, fmt.Errorf("parse manual maximum charge power: %w", err)
	}
	result.maxDischarge, err = parseE3dcPowerLimit(maxDischargeSetting)
	if err != nil {
		return e3dcPowerSettings{}, fmt.Errorf("parse manual maximum discharge power: %w", err)
	}
	return result, nil
}

// parseE3dcPowerLimit rejects negative or out-of-range watt values before converting to uint32.
func parseE3dcPowerLimit(message rscp.Message) (uint32, error) {
	value, err := rscpValue(message, cast.ToInt64E)
	if err != nil {
		return 0, err
	}
	if value < 0 || value > int64(^uint32(0)) {
		return 0, fmt.Errorf("must be between 0 and %d, got %d", ^uint32(0), value)
	}
	return uint32(value), nil
}

// rscpError combines errors at the supplied message level. Callers handle nested fields separately.
func rscpError(msg ...rscp.Message) error {
	var errs []error
	for _, m := range msg {
		if m.DataType == rscp.Error {
			errs = append(errs, errors.New(rscp.RscpError(cast.ToUint32(m.Value)).String()))
		}
	}
	return errors.Join(errs...)
}

// rscpValue checks for an RSCP error before passing the payload to the converter.
func rscpValue[T any](msg rscp.Message, fun func(any) (T, error)) (T, error) {
	var zero T
	if err := rscpError(msg); err != nil {
		return zero, err
	}

	if msg.Value == nil {
		return zero, fmt.Errorf("missing value for %s", msg.Tag)
	}
	return fun(msg.Value)
}

// rscpValues converts replies in request order and discards partial results on the first error.
func rscpValues[T any](msg []rscp.Message, fun func(any) (T, error)) ([]T, error) {
	res := make([]T, 0, len(msg))

	for _, m := range msg {
		v, err := rscpValue(m, fun)
		if err != nil {
			return nil, err
		}

		res = append(res, v)
	}

	return res, nil
}
