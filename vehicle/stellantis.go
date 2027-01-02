package vehicle

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	stellantis "github.com/fwelvering/stellantis-ssdp"
)

// upstream: https://github.com/hass-uconnect/py-stellantis-ssdp

func init() {
	registry.AddCtx("stellantis", NewStellantisFromConfig)
}

// Stellantis is an api.Vehicle implementation for cars of the Stellantis "2.0" apps
type Stellantis struct {
	*embed
	*stellantisProvider
	implement.Caps
}

// stellantisLog adapts the logger to the library
type stellantisLog struct{ *util.Logger }

func (l stellantisLog) Debugf(format string, args ...any) {
	l.DEBUG.Printf(format, args...)
}

// stellantisStore keeps the tokens of the library in the settings
type stellantisStore struct{}

func (stellantisStore) Load(key string, v any) error {
	return settings.Json(key, v)
}

// Save flushes right away, the servers rotate the tokens with every renewal
func (stellantisStore) Save(key string, v any) error {
	if err := settings.SetJson(key, v); err != nil {
		return err
	}
	return settings.Persist()
}

// NewStellantisFromConfig creates a new vehicle
func NewStellantisFromConfig(ctx context.Context, other map[string]any) (api.Vehicle, error) {
	cc := struct {
		embed    `mapstructure:",squash"`
		Brand    string
		User     string
		Password string
		VIN      string
		PIN      string
		SMSCode  string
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

	brand, err := stellantis.LookupBrand(cc.Brand)
	if err != nil {
		return nil, err
	}

	log := util.LoggerFromContext(ctx, "stellantis-"+strings.ToLower(cc.Brand)).Redact(cc.User, cc.Password, cc.VIN, cc.PIN, cc.SMSCode)

	lib := stellantis.Config{
		Client: request.NewClient(log),
		Store:  stellantisStore{},
		Log:    stellantisLog{log},
		Redact: log.RotatingSlot,
	}

	identity, err := stellantis.NewIdentity(lib, brand, cc.User, cc.Password)
	if err != nil {
		return nil, err
	}

	client := stellantis.NewAPI(lib, identity)

	vin, err := ensureVehicle(cc.VIN, client.Vehicles)
	if err != nil {
		return nil, err
	}

	v := &Stellantis{
		embed:              &cc.embed,
		stellantisProvider: newStellantisProvider(client, vin, cc.Cache),
		Caps:               implement.New(),
	}

	// the pin authorizes remote commands, which are used to wake the vehicle up
	if cc.PIN != "" {
		remote, err := stellantis.NewRemote(lib, identity, client, cc.PIN, cc.SMSCode)
		if err != nil {
			return nil, fmt.Errorf("remote commands: %w", err)
		}

		implement.Has(v, implement.Resurrector(func() error {
			if err := remote.WakeUp(vin); err != nil {
				return err
			}
			v.reset()
			return nil
		}))
	}

	return v, nil
}
