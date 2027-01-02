package vehicle

import (
	"context"
	"errors"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/oauth"
	"github.com/evcc-io/evcc/vehicle/volvo/connected"
)

// VolvoConnected is an api.Vehicle implementation for Volvo Connected Car vehicles
type VolvoConnected struct {
	*embed
	*connected.Provider
	implement.Caps
}

func init() {
	registry.AddCtx("volvo-connected", NewVolvoConnectedFromConfig)
}

// NewVolvoConnectedFromConfig creates a new VolvoConnected vehicle
func NewVolvoConnectedFromConfig(ctx context.Context, other map[string]any) (api.Vehicle, error) {
	cc := struct {
		embed       `mapstructure:",squash"`
		VIN         string
		VccApiKey   string
		Credentials oauth.ClientCredentials
		RedirectUri string
		Cache       time.Duration
	}{
		Cache: interval,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.VccApiKey == "" {
		return nil, errors.New("missing vccapikey")
	}

	if err := cc.Credentials.Error(); err != nil {
		return nil, err
	}

	log := util.LoggerFromContext(ctx, "volvo-connected").Redact(cc.VIN, cc.Credentials.ID, cc.Credentials.Secret, cc.VccApiKey)

	connect := func(location bool) (*VolvoConnected, error) {
		oc := connected.OAuthConfig(cc.Credentials.ID, cc.Credentials.Secret, cc.RedirectUri, location)
		ts, err := connected.NewOAuth(util.WithLogger(context.Background(), log), oc, cc.embed.GetTitle())
		if err != nil {
			return nil, err
		}

		api := connected.NewAPI(log, cc.VccApiKey, ts)

		vin, err := ensureVehicle(cc.VIN, api.Vehicles)
		if err != nil {
			return nil, err
		}

		v := &VolvoConnected{
			embed:    &cc.embed,
			Provider: connected.NewProvider(api, ts, vin, cc.Cache),
			Caps:     implement.New(),
		}

		if location {
			implement.Has(v, implement.VehiclePosition(v.Location))
		}

		return v, nil
	}

	if v, err := connect(true); err == nil {
		return v, nil
	}

	// applications without location:read permission
	v, err := connect(false)
	if err != nil {
		return nil, err
	}

	log.WARN.Println("vehicle location not available, add the location:read permission to your Volvo developer application")

	return v, nil
}
