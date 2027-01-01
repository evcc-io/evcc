package legacy

// upstream: https://github.com/pypolestar/pypolestar
// upstream: https://github.com/pypolestar/polestar_api custom_components
// upstream: https://github.com/TA2k/ioBroker.polestar main.js

import (
	"context"
	"fmt"
	"net/http"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/transport"
	"github.com/hasura/go-graphql-client"
	"golang.org/x/oauth2"
)

// https://github.com/kildahldev/unofficial-polestar-api

const AppBackendURI = "https://pc-api.polestar.com/eu-north-1/app-backend/api/graphql"

type API struct {
	client *graphql.Client
}

func NewAPI(log *util.Logger, identity oauth2.TokenSource) *API {
	// the app backend expects the token in a custom header, not as Authorization
	client := request.NewClient(log)
	client.Transport = &transport.Decorator{
		Base: client.Transport,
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

	return &API{
		client: graphql.NewClient(AppBackendURI, client),
	}
}

func (v *API) Vehicles(ctx context.Context) ([]ConsumerCar, error) {
	var res struct {
		Vdms struct {
			GetVehiclesInformation []ConsumerCar
		}
	}

	err := v.client.Query(ctx, &res, nil, graphql.OperationName("GetVDMSCars"))

	return res.Vdms.GetVehiclesInformation, err
}
