package meter

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/spali/go-rscp/rscp"
	"github.com/spf13/cast"
)

type E3dc struct {
	implement.Caps
	mu             sync.Mutex
	dischargeLimit uint32
	maxCharge      uint32          // device max battery charge power from sys specs
	maxDischarge   uint32          // device max battery discharge power from sys specs
	externalPower  bool            // whether to include power of external sources
	usage          templates.Usage // TODO check if we really want to depend on templates
	conn           *rscp.Client
	retry          func() error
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
		Timeout            time.Duration
	}{
		Timeout: request.Timeout,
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

	return NewE3dc(cfg, cc.Usage, cc.DischargeLimit, cc.ExternalPower, cc.batteryCapacity.Decorator(), cc.pvMaxACPower.Decorator(), cc.batterySocLimits.Decorator(), cc.batteryPowerLimits)
}

var e3dcOnce sync.Once

func NewE3dc(cfg rscp.ClientConfig, usage templates.Usage, dischargeLimit uint32, externalPower bool, capacity func() (float64, error), maxacpower func() float64, batterySocLimits func() (float64, float64, error), batteryPowerLimits batteryPowerLimits) (api.Meter, error) {
	e3dcOnce.Do(func() {
		log := util.NewLogger("e3dc")
		util.RouteLogrus(rscp.Log, log)
	})

	conn, err := rscp.NewClient(cfg)
	if err != nil {
		return nil, err
	}

	m := &E3dc{
		Caps:           implement.New(),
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

	implement.May(m, implement.MaxACPowerGetter(maxacpower))

	if usage == templates.UsageBattery {
		implement.May(m, implement.BatteryCapacity(capacity))
		implement.Has(m, implement.Battery(m.batterySoc))
		implement.May(m, implement.BatterySocLimiter(batterySocLimits))
		implement.Has(m, implement.BatteryPowerLimiter(m.powerLimits(batteryPowerLimits, maxacpower)))
		implement.Has(m, implement.BatteryController(m.getBatteryModes, m.setBatteryMode))
	}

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
	m.mu.Lock()
	defer m.mu.Unlock()

	switch mode {
	case api.BatteryHoldDischarge, api.BatteryCharge, api.BatteryHoldCharge:
		if err := m.sysSpecs(); err != nil {
			return err
		}
	}

	var messages []rscp.Message
	switch mode {
	case api.BatteryNormal:
		messages = []rscp.Message{
			e3dcPowerLimits(false, 0, 0),
			e3dcBatteryCharge(0),
		}
	case api.BatteryHoldDischarge:
		messages = []rscp.Message{
			e3dcPowerLimits(true, m.maxCharge, m.dischargeLimit),
			e3dcBatteryCharge(0),
		}
	case api.BatteryCharge:
		// manual charge alone does not stop the EMS from discharging into other loads
		messages = []rscp.Message{
			e3dcPowerLimits(true, m.maxCharge, m.dischargeLimit),
			e3dcBatteryCharge(50000), // max. 50kWh
		}
	case api.BatteryHoldCharge:
		messages = []rscp.Message{
			e3dcPowerLimits(true, 0, m.maxDischarge),
			e3dcBatteryCharge(0),
		}
	default:
		return errInvalidBatteryMode(mode)
	}

	res, err := m.retryMessages(messages)
	if err != nil {
		return err
	}

	return rscpError(res...)
}

// powerLimits returns the configured limits, a missing one is taken from the sys specs
func (m *E3dc) powerLimits(limits batteryPowerLimits, maxACPower func() float64) func() (float64, float64, error) {
	return func() (float64, float64, error) {
		charge, discharge := limits.MaxChargePower, limits.MaxDischargePower

		if charge == 0 || discharge == 0 {
			m.mu.Lock()
			defer m.mu.Unlock()

			// a missing rating is no device failure
			if err := m.sysSpecs(); err != nil && !isRatingUnavailable(err) {
				return 0, 0, err
			}
			charge = cmp.Or(charge, float64(m.maxCharge))
			discharge = cmp.Or(discharge, float64(m.maxDischarge))
		}

		var ac float64
		if maxACPower != nil {
			ac = maxACPower()
		}

		return charge, maxDischargePower(discharge, ac), nil
	}
}

// sysSpecs caches the device's max battery charge/discharge power
func (m *E3dc) sysSpecs() error {
	if m.maxCharge > 0 && m.maxDischarge > 0 {
		return nil
	}

	res, err := m.retryMessage(*rscp.NewMessage(rscp.EMS_REQ_GET_SYS_SPECS, nil))
	if err != nil {
		return err
	}

	specs, err := rscpValue(*res, func(v any) ([]rscp.Message, error) {
		specs, ok := v.([]rscp.Message)
		if !ok {
			return nil, fmt.Errorf("invalid sys specs: %T", v)
		}
		return specs, nil
	})
	if err != nil {
		return err
	}

	return m.parseSysSpecs(specs)
}

func (m *E3dc) parseSysSpecs(specs []rscp.Message) error {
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
			m.maxCharge = value
		case "maxBatDischargPower": // sic
			m.maxDischarge = value
		}
	}

	if m.maxCharge == 0 || m.maxDischarge == 0 {
		return fmt.Errorf("missing battery power limits in sys specs: %w", errRatingUnavailable)
	}

	return nil
}

func e3dcPowerLimits(active bool, maxCharge, maxDischarge uint32) rscp.Message {
	contents := []rscp.Message{
		*rscp.NewMessage(rscp.EMS_POWER_LIMITS_USED, active),
	}

	if active {
		contents = append(contents,
			*rscp.NewMessage(rscp.EMS_MAX_CHARGE_POWER, maxCharge),
			*rscp.NewMessage(rscp.EMS_MAX_DISCHARGE_POWER, maxDischarge),
		)
	}

	return *rscp.NewMessage(rscp.EMS_REQ_SET_POWER_SETTINGS, contents)
}

func e3dcBatteryCharge(amount uint32) rscp.Message {
	return *rscp.NewMessage(rscp.EMS_REQ_START_MANUAL_CHARGE, amount)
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
