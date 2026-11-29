package legacy

import (
	"context"
	"fmt"
	"net/http"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/transport"
	"github.com/hasura/go-graphql-client"
	"golang.org/x/oauth2"
)

// https://github.com/leeyuentuen/polestar_api
// https://github.com/TA2k/ioBroker.polestar

const (
	ApiURI   = "https://pc-api.polestar.com/eu-north-1"
	ApiURIv2 = ApiURI + "/mystar-v2"

	// mystar-v2 rejects Keycloak tokens for the vehicle list, the current app uses this
	AppBackendURI = ApiURI + "/app-backend/api/graphql"
)

type API struct {
	client, appClient *graphql.Client
}

func NewAPI(log *util.Logger, identity oauth2.TokenSource) *API {
	httpClient := request.NewClient(log)

	// replace client transport with authenticated transport
	httpClient.Transport = &oauth2.Transport{
		Base:   httpClient.Transport,
		Source: identity,
	}

	// the app backend expects the token in a custom header, not as Authorization
	appClient := request.NewClient(log)
	appClient.Transport = &transport.Decorator{
		Base: appClient.Transport,
		Decorator: func(req *http.Request) error {
			// token must not follow redirects to other hosts
			if req.URL.Host != "pc-api.polestar.com" {
				return fmt.Errorf("unexpected host: %s", req.URL.Host)
			}

			token, err := identity.Token()
			if err != nil {
				return fmt.Errorf("app backend token: %w", err)
			}

			for k, v := range map[string]string{
				"User-Agent":                      "PolestarApp/5.11.0b1111 Android/14",
				"X-Polestar-Force-Update-Version": "5.11.0",
				"X-Polestar-Locale":               "SE",
				"X-PolestarId-Authorization":      "Bearer " + token.AccessToken,
				"X-Apollo-Operation-Name":         "GetVDMSCars",
			} {
				req.Header.Set(k, v)
			}

			return nil
		},
	}

	v := &API{
		client:    graphql.NewClient(ApiURIv2, httpClient),
		appClient: graphql.NewClient(AppBackendURI, appClient),
	}

	return v
}

func (v *API) Vehicles(ctx context.Context) ([]ConsumerCar, error) {
	var res struct {
		Vdms struct {
			GetVehiclesInformation []ConsumerCar
		}
	}

	err := v.appClient.Query(ctx, &res, nil, graphql.OperationName("GetVDMSCars"))

	return res.Vdms.GetVehiclesInformation, err
}

func (v *API) CarTelemetry(ctx context.Context, vin string) (CarTelemetryData, error) {
	var res struct {
		CarTelemetryData `graphql:"carTelematicsV2(vins: $vins)"`
	}

	err := v.client.Query(ctx, &res, map[string]any{
		"vins": []string{vin},
	}, graphql.OperationName("CarTelematicsV2"))

	// Filter data for the requested VIN
	var filteredData CarTelemetryData

	// Filter health data
	for _, health := range res.CarTelemetryData.Health {
		if health.VIN == vin {
			filteredData.Health = append(filteredData.Health, health)
		}
	}

	// Filter battery data
	for _, battery := range res.CarTelemetryData.Battery {
		if battery.VIN == vin {
			filteredData.Battery = append(filteredData.Battery, battery)
		}
	}

	// Filter odometer data
	for _, odometer := range res.CarTelemetryData.Odometer {
		if odometer.VIN == vin {
			filteredData.Odometer = append(filteredData.Odometer, odometer)
		}
	}

	return filteredData, err
}

// Odometer returns the odometer reading in km for the given VIN.
// The gRPC battery service does not expose odometer data, so it is queried
// via GraphQL. Only the odometer field is requested, avoiding the removed
// battery chargingStatus field that breaks the full telematics query.
func (v *API) Odometer(ctx context.Context, vin string) (float64, error) {
	var res struct {
		CarTelematicsV2 struct {
			Odometer []OdometerData
		} `graphql:"carTelematicsV2(vins: $vins)"`
	}

	if err := v.client.Query(ctx, &res, map[string]any{
		"vins": []string{vin},
	}, graphql.OperationName("CarTelematicsV2")); err != nil {
		return 0, err
	}

	for _, o := range res.CarTelematicsV2.Odometer {
		if o.VIN == vin {
			return float64(o.OdometerMeters) / 1e3, nil
		}
	}

	return 0, api.ErrNotAvailable
}
