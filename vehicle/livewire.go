package vehicle

// upstream: https://github.com/j4velin/livewire-pairing

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/vehicle/livewire"
)

// LiveWire is an api.Vehicle implementation for LiveWire motorcycles
type LiveWire struct {
	*embed
	*livewire.Provider
}

func init() {
	registry.AddCtx("livewire", NewLiveWireFromConfig)
}

// NewLiveWireFromConfig creates a new vehicle
func NewLiveWireFromConfig(ctx context.Context, other map[string]any) (api.Vehicle, error) {
	cc := struct {
		embed               `mapstructure:",squash"`
		User, Password, VIN string
		DeviceUUID          string
		Cache               time.Duration
	}{
		Cache: interval,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.User == "" || cc.Password == "" {
		return nil, api.ErrMissingCredentials
	}

	// the device uuid is created and paired with the motorcycle by the pairing script
	if cc.DeviceUUID == "" {
		return nil, errors.New("missing deviceUUID, run the pairing script first")
	}
	if _, err := uuid.Parse(cc.DeviceUUID); err != nil {
		return nil, fmt.Errorf("invalid deviceUUID: %w", err)
	}

	log := util.LoggerFromContext(ctx, "livewire").Redact(cc.User, cc.Password, cc.DeviceUUID)

	identity := livewire.NewIdentity(log, cc.User, cc.Password, cc.DeviceUUID)
	if err := identity.Login(); err != nil {
		return nil, err
	}

	res := livewire.NewAPI(log, identity)

	vehicle, err := ensureVehicleEx(cc.VIN, res.Vehicles,
		func(v livewire.Bike) (string, error) {
			return v.VIN, nil
		},
	)
	if err != nil {
		return nil, err
	}

	if !vehicle.PairingStatus {
		log.WARN.Println("deviceUUID is not paired with the motorcycle, run the pairing script")
	}

	v := &LiveWire{
		embed:    &cc.embed,
		Provider: livewire.NewProvider(res, vehicle.ID, cc.Cache),
	}

	return v, nil
}
