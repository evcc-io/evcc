package meter

import (
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/meter/e3dc"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/sirupsen/logrus"
	"github.com/spali/go-rscp/rscp"
)

// E3dc implements the meter and battery-control interfaces for an E3/DC system.
type E3dc struct {
	implement.Caps
	externalPower bool             // whether to include power of external sources
	usage         templates.Usage  // TODO check if we really want to depend on templates
	conn          *e3dc.Connection // RSCP connection to the E3DC device
}

// init registers the E3/DC RSCP meter factory.
func init() {
	registry.Add("e3dc-rscp", NewE3dcFromConfig)
}

// NewE3dcFromConfig decodes the template configuration and initializes the E3/DC meter.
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
		MaxGridPower       uint32
		SupportTimeout     time.Duration
		Timeout            time.Duration
	}{
		Timeout: request.Timeout,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}
	if cc.SupportTimeout < 0 {
		return nil, fmt.Errorf("supporttimeout must be non-negative")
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

	socLimits := cc.batterySocLimits.Decorator()
	minSoc, maxSoc := 0.0, 100.0
	if socLimits != nil {
		var limitsErr error
		minSoc, maxSoc, limitsErr = socLimits()
		if limitsErr != nil {
			return nil, limitsErr
		}
	}

	controlConfig := e3dc.ControlConfig{
		DischargeLimit: cc.DischargeLimit,
		MaxGridPower:   defaultE3dcMaxGridPower,
		SupportTimeout: defaultE3dcSupportTimeout,
		MinSoc:         minSoc,
		MaxSoc:         maxSoc,
	}
	if _, ok := other["maxgridpower"]; ok {
		controlConfig.MaxGridPower = float64(cc.MaxGridPower)
	}
	if _, ok := other["supporttimeout"]; ok {
		controlConfig.SupportTimeout = cc.SupportTimeout
	}

	return NewE3dc(cfg, cc.Usage, controlConfig, cc.ExternalPower, cc.batteryCapacity.Decorator(), cc.pvMaxACPower.Decorator(), socLimits, cc.batteryPowerLimits.Decorator())
}

var e3dcOnce sync.Once

const (
	// defaultE3dcMaxGridPower is the grid import threshold for HoldCharge discharge support.
	defaultE3dcMaxGridPower = 200
	// defaultE3dcSupportTimeout is how long high grid import must persist before discharging.
	defaultE3dcSupportTimeout = time.Minute
)

// NewE3dc creates the RSCP meter and starts battery control when battery usage is configured.
func NewE3dc(cfg rscp.ClientConfig, usage templates.Usage, controlConfig e3dc.ControlConfig, externalPower bool, capacity func() (float64, error), maxacpower func() float64, batterySocLimits, batteryPowerLimits func() (float64, float64, error)) (api.Meter, error) {
	e3dcOnce.Do(func() {
		log := util.NewLogger("e3dc")
		rscp.Log.SetLevel(logrus.DebugLevel)
		rscp.Log.SetOutput(log.TRACE.Writer())
	})

	conn, err := e3dc.CreateConnection(cfg)
	if err != nil {
		return nil, err
	}

	m := &E3dc{
		Caps:          implement.New(),
		usage:         usage,
		conn:          conn,
		externalPower: externalPower,
	}

	implement.May(m, implement.BatterySocLimiter(batterySocLimits))
	implement.May(m, implement.BatteryPowerLimiter(batteryPowerLimits))
	implement.May(m, implement.MaxACPowerGetter(maxacpower))

	if usage == templates.UsageBattery {
		implement.May(m, implement.BatteryCapacity(capacity))
		implement.Has(m, implement.Battery(m.conn.BatterySoc))
		implement.Has(m, implement.BatteryController(m.getBatteryModes, m.setBatteryMode))
		if err := m.conn.StartControl(controlConfig); err != nil {
			m.conn.Close()
			return nil, err
		}
	}

	return m, nil
}

// getBatteryModes returns the battery modes supported by the E3/DC controller.
func (m *E3dc) getBatteryModes() []api.BatteryMode {
	return []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge, api.BatteryHoldCharge}
}

// setBatteryMode queues a requested battery mode for the control loop.
func (m *E3dc) setBatteryMode(mode api.BatteryMode) error {
	return m.conn.SetBatteryMode(mode)
}

// CurrentPower returns the configured E3/DC power measurement.
func (m *E3dc) CurrentPower() (float64, error) {
	return m.conn.CurrentPower(m.usage, m.externalPower)
}
