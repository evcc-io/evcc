package vehicle

// upstream: https://github.com/TA2k/ioBroker.nissan main.js

import (
	"context"
	"fmt"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/vehicle/nissan"
)

// Credits to
//   https://github.com/Tobiaswk/dartnissanconnect
//   https://github.com/mitchellrj/kamereon-python
//   https://gitlab.com/tobiaswkjeldsen/carwingsflutter
// upstream: https://github.com/dan-r/HomeAssistant-NissanConnect custom_components

// Nissan is an api.Vehicle implementation for Nissan cars
type Nissan struct {
	*embed
	*nissan.Provider
}

func init() {
	registry.AddCtx("nissan", NewNissanFromConfig)
}

// NewNissanFromConfig creates a new vehicle
func NewNissanFromConfig(ctx context.Context, other map[string]any) (api.Vehicle, error) {
	cc := struct {
		embed               `mapstructure:",squash"`
		User, Password, VIN string
		Version             string
		Expiry              time.Duration
		Cache               time.Duration
	}{
		Version: "v1", // battery api version: v3 for Ariya/Micra
		Expiry:  expiry,
		Cache:   interval,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.User == "" || cc.Password == "" {
		return nil, api.ErrMissingCredentials
	}

	v := &Nissan{
		embed: &cc.embed,
	}

	log := util.LoggerFromContext(ctx, "nissan").Redact(cc.User, cc.Password, cc.VIN)

	identity, err := nissan.NewIdentity(log, cc.User, cc.Password)
	if err != nil {
		return v, fmt.Errorf("login failed: %w", err)
	}

	api := nissan.NewAPI(log, identity)

	vehicle, err := ensureVehicleEx(cc.VIN, api.Vehicles, func(v nissan.Vehicle) (string, error) {
		return v.VIN, nil
	})

	if err == nil {
		var canGen string
		if vehicle.CanGeneration != nil {
			canGen = fmt.Sprint(vehicle.CanGeneration)
		}
		v.Provider = nissan.NewProvider(api, vehicle.VIN, cc.Version, canGen, cc.Expiry, cc.Cache)
	}

	return v, err
}
