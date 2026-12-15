package vehicle

import (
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
		Cache    time.Duration
	}{
		Brand: "jeep",
		Cache: interval,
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

	log := util.NewLogger("ssdp-" + strings.ToLower(cc.Brand)).Redact(cc.User, cc.Password, cc.VIN)

	identity, err := ssdp.NewIdentity(log, brand, cc.User, cc.Password)
	if err != nil {
		return nil, err
	}

	client := ssdp.NewAPI(log, identity)

	vin, err := ensureVehicle(cc.VIN, client.Vehicles)
	if err != nil {
		return nil, err
	}

	return &SSDP{
		embed:    &cc.embed,
		Provider: ssdp.NewProvider(client, vin, cc.Cache),
	}, nil
}
