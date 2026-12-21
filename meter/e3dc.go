package meter

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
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

type E3dc struct {
	implement.Caps
	log            *util.Logger
	mu             sync.Mutex
	control        *batteryControl
	dischargeLimit uint32
	externalPower  bool            // whether to include power of external sources
	usage          templates.Usage // TODO check if we really want to depend on templates
	conn           *rscp.Client
	retry          func() error
	closeOnce      sync.Once
	closeErr       error
	unregister     func()
}

func init() {
	registry.Add("e3dc-rscp", NewE3dcFromConfig)
}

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

	m.retry = func() (err error) {
		m.conn.Disconnect()
		m.conn, err = rscp.NewClient(cfg)
		return err
	}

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

// retryMessage executes a single message request with retry
func (m *E3dc) retryMessage(msg rscp.Message) (*rscp.Message, error) {
	result, err := m.conn.Send(msg)
	if err == nil {
		return result, nil
	}

	if err := m.retry(); err != nil {
		return nil, err
	}

	return m.conn.Send(msg)
}

// retryMessages executes a multiple message request with retry
func (m *E3dc) retryMessages(msgs []rscp.Message) ([]rscp.Message, error) {
	result, err := m.conn.SendMultiple(msgs)
	if err == nil {
		return result, nil
	}

	if err := m.retry(); err != nil {
		return nil, err
	}

	return m.conn.SendMultiple(msgs)
}

func (m *E3dc) CurrentPower() (float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	switch m.usage {
	case templates.UsageGrid:
		res, err := m.retryMessage(*rscp.NewMessage(rscp.EMS_REQ_POWER_GRID, nil))
		if err != nil {
			return 0, err
		}
		return rscpValue(*res, cast.ToFloat64E)

	case templates.UsagePV:
		res, err := m.retryMessages([]rscp.Message{
			*rscp.NewMessage(rscp.EMS_REQ_POWER_PV, nil),
			*rscp.NewMessage(rscp.EMS_REQ_POWER_ADD, nil),
		})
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
		res, err := m.retryMessage(*rscp.NewMessage(rscp.EMS_REQ_POWER_BAT, nil))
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

func (m *E3dc) batterySoc() (float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	res, err := m.retryMessage(*rscp.NewMessage(rscp.EMS_REQ_BAT_SOC, nil))
	if err != nil {
		return 0, err
	}

	return rscpValue(*res, cast.ToFloat64E)
}

func (m *E3dc) getBatteryModes() []api.BatteryMode {
	return []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge, api.BatteryHoldCharge}
}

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

// Close stops the battery controller and disconnects the E3/DC client.
func (m *E3dc) Close() error {
	m.closeOnce.Do(func() {
		if m.unregister != nil {
			m.unregister()
		}

		var errs []error
		if m.control != nil {
			if err := m.control.stopAndReset(); err != nil {
				errs = append(errs, err)
			}
		}

		m.mu.Lock()
		if err := m.conn.Disconnect(); err != nil {
			errs = append(errs, err)
		}
		m.mu.Unlock()
		m.closeErr = errors.Join(errs...)
	})
	return m.closeErr
}

func (m *E3dc) controlSettings() (float64, uint32, uint32, error) {
	readings, err := m.retryMessages([]rscp.Message{
		*rscp.NewMessage(rscp.SE_REQ_EP_RESERVE, nil),
		*rscp.NewMessage(rscp.EMS_REQ_GET_POWER_SETTINGS, nil),
	})
	if err != nil {
		return 0, 0, 0, err
	}
	if len(readings) != 2 {
		return 0, 0, 0, fmt.Errorf("invalid e3dc control setting count: %d", len(readings))
	}

	reserveSoc, err := parseEmergencyPowerReserveSoc(readings[0])
	if err != nil {
		return 0, 0, 0, err
	}

	powerSettings, err := parseE3dcPowerSettings(readings[1])
	if err != nil {
		return 0, 0, 0, err
	}
	if powerSettings.powerLimitsUsed {
		m.log.TRACE.Printf("e3dc control power limits source=manual settings charge=%dW discharge=%dW",
			powerSettings.maxCharge, powerSettings.maxDischarge)
		return reserveSoc, powerSettings.maxCharge, powerSettings.maxDischarge, nil
	}

	specsResponse, err := m.retryMessage(*rscp.NewMessage(rscp.EMS_REQ_GET_SYS_SPECS, nil))
	if err != nil {
		return 0, 0, 0, err
	}
	specs, err := rscpValue(*specsResponse, func(v any) ([]rscp.Message, error) {
		specs, ok := v.([]rscp.Message)
		if !ok {
			return nil, fmt.Errorf("invalid sys specs: %T", v)
		}
		return specs, nil
	})
	if err != nil {
		return 0, 0, 0, err
	}

	var maxCharge, maxDischarge uint32
	for _, spec := range specs {
		var name string
		var value uint32
		els, _ := spec.Value.([]rscp.Message)
		for _, el := range els {
			switch el.Tag {
			case rscp.EMS_SYS_SPEC_NAME:
				name = cast.ToString(el.Value)
			case rscp.EMS_SYS_SPEC_VALUE_INT:
				value = cast.ToUint32(el.Value)
			}
		}

		switch name {
		case "maxBatChargePower":
			maxCharge = value
		case "maxBatDischargPower": // sic
			maxDischarge = value
		}
	}

	if maxCharge == 0 || maxDischarge == 0 {
		return 0, 0, 0, errors.New("missing battery power limits in sys specs")
	}

	m.log.TRACE.Printf("e3dc control power limits source=system specs charge=%dW discharge=%dW",
		maxCharge, maxDischarge)
	return reserveSoc, maxCharge, maxDischarge, nil
}

type e3dcPowerSettings struct {
	powerLimitsUsed bool
	maxCharge       uint32
	maxDischarge    uint32
}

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

func rscpError(msg ...rscp.Message) error {
	var errs []error
	for _, m := range msg {
		if m.DataType == rscp.Error {
			errs = append(errs, errors.New(rscp.RscpError(cast.ToUint32(m.Value)).String()))
		}
	}
	return errors.Join(errs...)
}

func rscpValue[T any](msg rscp.Message, fun func(any) (T, error)) (T, error) {
	var zero T
	if err := rscpError(msg); err != nil {
		return zero, err
	}

	return fun(msg.Value)
}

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
