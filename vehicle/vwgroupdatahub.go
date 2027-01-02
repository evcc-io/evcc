package vehicle

import (
	"context"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/vehicle/vw/eudataact"
)

// https://github.com/TA2k/ioBroker.vw-connect (EU Data Act data source)

// VWGroupDatahub is an api.Vehicle implementation for the VW group
// "EU Data Act" data portal (eu-data-act.vwgroup-datahub.com)
type VWGroupDatahub struct {
	*embed
	*eudataact.Provider
}

func init() {
	registry.AddCtx("vwgroup-datahub", NewVWGroupDatahubFromConfig)
	registry.AddCtx("drivesomethinggreater", NewVWGroupDatahubFromConfig) // deprecated
}

// NewVWGroupDatahubFromConfig creates a new vehicle
func NewVWGroupDatahubFromConfig(ctx context.Context, other map[string]any) (api.Vehicle, error) {
	cc := struct {
		embed                      `mapstructure:",squash"`
		Brand, User, Password, VIN string
		Cache                      time.Duration
		SocKeys, LimitKeys         []string
	}{
		Brand: "Volkswagen",
		Cache: interval,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.User == "" || cc.Password == "" {
		return nil, api.ErrMissingCredentials
	}

	v := &VWGroupDatahub{
		embed: &cc.embed,
	}

	log := util.LoggerFromContext(ctx, "dsg").Redact(cc.User, cc.Password, cc.VIN)

	api, err := eudataact.NewAPI(log, cc.Brand, cc.User, cc.Password)
	if err != nil {
		return nil, err
	}

	vehicle, err := ensureVehicleEx(
		cc.VIN, api.Vehicles,
		func(v eudataact.Vehicle) (string, error) {
			return v.Vin(), nil
		},
	)

	if err == nil {
		v.fromVehicle(vehicle.Name(), 0)
		v.Provider = eudataact.NewProvider(log, api, vehicle.Vin(), cc.Cache, cc.SocKeys, cc.LimitKeys)
	}

	return v, err
}
