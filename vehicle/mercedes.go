package vehicle

// upstream: https://github.com/ReneNulschDE/mbapi2020 custom_components

import (
	"context"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/oauth"
	"github.com/evcc-io/evcc/vehicle/mercedes"
)

// Mercedes is an api.Vehicle implementation for Mercedes-Benz cars
type Mercedes struct {
	*embed
	*mercedes.Provider
}

func init() {
	registry.AddCtx("mercedes", NewMercedesFromConfig)
}

// NewMercedesFromConfig creates a new vehicle
func NewMercedesFromConfig(ctx context.Context, other map[string]any) (api.Vehicle, error) {
	cc := struct {
		embed    `mapstructure:",squash"`
		Tokens   oauth.Tokens
		User     string
		Account_ string `mapstructure:"account"` // TODO deprecated
		VIN      string
		Cache    time.Duration
		Region   string
	}{
		Cache: interval,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	token, err := cc.Tokens.Token()
	if err != nil {
		return nil, err
	}

	if cc.User == "" && cc.Account_ != "" {
		cc.User = cc.Account_
	}

	log := util.LoggerFromContext(ctx, "mercedes").Redact(cc.Tokens.Secrets()...)
	identity, err := mercedes.NewIdentity(log, token, cc.User, cc.Region)
	if err != nil {
		return nil, err
	}

	api := mercedes.NewAPI(log, identity)

	cc.VIN, err = ensureVehicle(cc.VIN, api.Vehicles)
	if err != nil {
		return nil, err
	}

	v := &Mercedes{
		embed:    &cc.embed,
		Provider: mercedes.NewProvider(api, cc.VIN, cc.Cache),
	}

	return v, err
}
