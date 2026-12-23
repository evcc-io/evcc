package meter

import (
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/meter/homematic"
	"github.com/evcc-io/evcc/util"
)

// Homematic CCU meter implementation
type CCU struct {
	implement.Caps
	conn  *homematic.Connection
	usage string
}

func init() {
	registry.Add("homematic", NewCCUFromConfig)
}

// NewCCUFromConfig creates a Homematic meter from generic config
func NewCCUFromConfig(other map[string]any) (api.Meter, error) {
	cc := struct {
		URI           string
		Device        string
		MeterChannel  string
		SwitchChannel string
		User          string
		Password      string
		Usage         string
		Cache         time.Duration
	}{
		Cache: time.Second,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewCCU(cc.URI, cc.Device, cc.MeterChannel, cc.SwitchChannel, cc.User, cc.Password, cc.Usage, cc.Cache)
}

// NewCCU creates a new connection with usage for meter
func NewCCU(uri, deviceid, meterid, switchid, user, password, usage string, cache time.Duration) (*CCU, error) {
	conn, err := homematic.NewConnection(uri, deviceid, meterid, switchid, user, password, cache)
	if err != nil {
		return nil, err
	}

	m := &CCU{
		Caps:  implement.New(),
		conn:  conn,
		usage: usage,
	}

	if conn.HasSinglePhase() {
		implement.Has(m, implement.MeterCurrent(conn.Current))
		implement.Has(m, implement.MeterVoltage(conn.Voltage))
	}

	return m, nil
}

// CurrentPower implements the api.Meter interface
func (c *CCU) CurrentPower() (float64, error) {
	if c.usage == "grid" {
		return c.conn.GridCurrentPower()
	}
	return c.conn.CurrentPower()
}

var _ api.MeterEnergy = (*CCU)(nil)

// TotalEnergy implements the api.MeterEnergy interface
func (c *CCU) TotalEnergy() (float64, error) {
	if c.usage == "grid" {
		return c.conn.GridTotalEnergy()
	}
	return c.conn.TotalEnergy()
}
