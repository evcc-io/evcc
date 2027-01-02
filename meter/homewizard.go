package meter

import (
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/meter/homewizard"
	"github.com/evcc-io/evcc/util"
)

// productTypeP1Meter is the product_type HomeWizard's P1 Meter reports; only
// that product exposes a billing-grade peak, read from the DSO's own meter.
const productTypeP1Meter = "HWE-P1"

// HomeWizard meter implementation
type HomeWizard struct {
	implement.Caps
	conn *homewizard.Connection
}

// HomeWizard meter implementation
func init() {
	registry.Add("homewizard", NewHomeWizardFromConfig)
}

// NewHomeWizardFromConfig creates a HomeWizard meter from generic config
func NewHomeWizardFromConfig(other map[string]any) (api.Meter, error) {
	cc := struct {
		URI   string
		Usage string
		Cache time.Duration
	}{
		Cache: time.Second,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewHomeWizard(cc.URI, cc.Usage, cc.Cache)
}

// NewHomeWizard creates HomeWizard meter
func NewHomeWizard(uri string, usage string, cache time.Duration) (*HomeWizard, error) {
	conn, err := homewizard.NewConnection(uri, usage, cache)
	if err != nil {
		return nil, err
	}

	c := &HomeWizard{
		Caps: implement.New(),
		conn: conn,
	}

	if conn.ProductType == productTypeP1Meter {
		implement.Has(c, implement.MeterPeakPower(conn.PeakPower))
	}

	return c, nil
}

var _ api.Meter = (*HomeWizard)(nil)

// CurrentPower implements the api.Meter interface
func (c *HomeWizard) CurrentPower() (float64, error) {
	return c.conn.CurrentPower()
}

var _ api.MeterEnergy = (*HomeWizard)(nil)

// TotalEnergy implements the api.MeterEnergy interface
func (c *HomeWizard) TotalEnergy() (float64, error) {
	return c.conn.TotalEnergy()
}

var _ api.PhaseCurrents = (*HomeWizard)(nil)

// Currents implements the api.PhaseCurrents interface
func (c *HomeWizard) Currents() (float64, float64, float64, error) {
	return c.conn.Currents()
}

var _ api.PhasePowers = (*HomeWizard)(nil)

// Powers implements the api.PhasePowers interface
func (c *HomeWizard) Powers() (float64, float64, float64, error) {
	return c.conn.Powers()
}

var _ api.PhaseVoltages = (*HomeWizard)(nil)

// Voltages implements the api.PhaseVoltages interface
func (c *HomeWizard) Voltages() (float64, float64, float64, error) {
	return c.conn.Voltages()
}
