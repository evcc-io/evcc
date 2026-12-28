package charger

import (
	"errors"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/charger/adax"
	"github.com/evcc-io/evcc/util"
)

// Adax charger implementation, switches heating of a room
type Adax struct {
	*switchSocket
	api  *adax.API
	room int64
}

func init() {
	registry.Add("adax", NewAdaxFromConfig)
}

// NewAdaxFromConfig creates an Adax charger from generic config
func NewAdaxFromConfig(other map[string]any) (api.Charger, error) {
	cc := struct {
		embed        `mapstructure:",squash"`
		ClientID     string
		ClientSecret string
		Room         int64
		Power        float64
	}{
		embed: embed{
			Icon_:     "heater",
			Features_: []api.Feature{api.Heating, api.IntegratedDevice, api.SwitchDevice},
		},
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.ClientID == "" || cc.ClientSecret == "" {
		return nil, api.ErrMissingCredentials
	}

	if cc.Room == 0 {
		return nil, errors.New("missing room")
	}

	if cc.Power <= 0 {
		return nil, errors.New("power must be positive")
	}

	c := &Adax{
		api:  adax.Instance(cc.ClientID, cc.ClientSecret),
		room: cc.Room,
	}

	// the api has no current power, negative standby power assumes the rated power while enabled
	c.switchSocket = NewSwitchSocket(&cc.embed, c.Enabled, nil, -cc.Power)

	return c, nil
}

// Enabled implements the api.Charger interface
func (c *Adax) Enabled() (bool, error) {
	room, err := c.api.Room(c.room)
	if err != nil {
		return false, err
	}

	if room.HeatingEnabled == nil {
		return false, api.ErrNotAvailable
	}

	return *room.HeatingEnabled, nil
}

// Enable implements the api.Charger interface
func (c *Adax) Enable(enable bool) error {
	return c.api.EnableHeating(c.room, enable)
}

var _ api.Battery = (*Adax)(nil)

// Soc implements the api.Battery interface, returning the room temperature in °C
func (c *Adax) Soc() (float64, error) {
	room, err := c.api.Room(c.room)
	if err != nil {
		return 0, err
	}

	if room.Temperature == nil {
		return 0, api.ErrNotAvailable
	}

	return float64(*room.Temperature) / 100, nil
}

var _ api.SocLimiter = (*Adax)(nil)

// GetLimitSoc implements the api.SocLimiter interface, returning the target temperature in °C
func (c *Adax) GetLimitSoc() (int64, error) {
	room, err := c.api.Room(c.room)
	if err != nil {
		return 0, err
	}

	if room.TargetTemperature == nil {
		return 0, api.ErrNotAvailable
	}

	return *room.TargetTemperature / 100, nil
}
