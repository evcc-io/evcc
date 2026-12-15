package vehicle

import (
	"fmt"
	"strings"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/vehicle/ssdp"
)

// https://github.com/hass-uconnect/py-stellantis-ssdp

func init() {
	registry.Add("ssdp", NewSSDPFromConfig)
}

// SSDP is an api.Vehicle implementation for cars of the Stellantis "2.0" apps
type SSDP struct {
	*embed
	*ssdp.Provider
}

// NewSSDPFromConfig creates a new vehicle
func NewSSDPFromConfig(other map[string]any) (api.Vehicle, error) {
	cc := struct {
		embed    `mapstructure:",squash"`
		Brand    string
		User     string
		Password string
		VIN      string
		PIN      string
		SMSCode  string
		Expiry   time.Duration
		Cache    time.Duration
	}{
		Brand:  "jeep",
		Expiry: expiry,
		Cache:  interval,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.User == "" || cc.Password == "" {
		return nil, api.ErrMissingCredentials
	}

	brand, err := ssdp.LookupBrand(cc.Brand)
	if err != nil {
		return nil, err
	}

	log := util.NewLogger("ssdp-" + strings.ToLower(cc.Brand)).Redact(cc.User, cc.Password, cc.VIN, cc.PIN, cc.SMSCode)

	identity, err := ssdp.NewIdentity(log, brand, cc.User, cc.Password)
	if err != nil {
		return nil, err
	}

	client := ssdp.NewAPI(log, identity)

	vin, err := ensureVehicle(cc.VIN, client.Vehicles)
	if err != nil {
		return nil, err
	}

	var wake func() error

	// the pin authorizes remote commands, which are used to wake the vehicle up for fresh data
	if cc.PIN != "" {
		remote, err := ssdp.NewRemote(log, identity, client, cc.PIN, cc.SMSCode)
		if err != nil {
			return nil, fmt.Errorf("remote commands: %w", err)
		}

		wake = func() error { return remote.WakeUp(vin) }
	}

	return &SSDP{
		embed:    &cc.embed,
		Provider: ssdp.NewProvider(log, client, vin, cc.Cache, cc.Expiry, wake),
	}, nil
}
