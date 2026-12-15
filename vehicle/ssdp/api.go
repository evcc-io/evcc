package ssdp

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/transport"
)

// API is the client of the SSDP gateway
type API struct {
	*request.Helper
	identity *Identity
}

// NewAPI creates the gateway client
func NewAPI(log *util.Logger, identity *Identity) *API {
	v := &API{
		Helper:   request.NewHelper(log),
		identity: identity,
	}

	v.Client.Transport = &transport.Decorator{
		Base: v.Client.Transport,
		Decorator: func(req *http.Request) error {
			token, err := identity.Token()
			if err != nil {
				return err
			}

			uid, err := token.UserID()
			if err != nil {
				return err
			}

			for key, value := range map[string]string{
				"Authorization":       "Bearer " + token.Access,
				"user-id":             uid,
				"token-type":          "CVSToken",
				"token-subtype":       "SSDP",
				"x-introspect-realm":  realm,
				"X-IBM-Client-Id":     gatewayID,
				"X-IBM-Client-Secret": gatewaySecret,
				"Accept":              request.JSONContent,
			} {
				req.Header.Set(key, value)
			}

			return nil
		},
	}

	return v
}

// getJSON requests the url. A rejected token is renewed once.
func (v *API) getJSON(uri string, res any) error {
	err := v.GetJSON(uri, res)

	if se, ok := errors.AsType[*request.StatusError](err); ok && se.HasStatus(http.StatusUnauthorized) {
		v.identity.Invalidate()
		err = v.GetJSON(uri, res)
	}

	return err
}

// Vehicles returns the VINs of the account
func (v *API) Vehicles() ([]string, error) {
	var res struct {
		Embedded struct {
			Vehicles []struct {
				VIN string
			}
		} `json:"_embedded"`
	}

	if err := v.getJSON(BaseURL+"/accounts/vehicles", &res); err != nil {
		return nil, err
	}

	vins := make([]string, 0, len(res.Embedded.Vehicles))
	for _, vv := range res.Embedded.Vehicles {
		if vv.VIN != "" {
			vins = append(vins, vv.VIN)
		}
	}

	return vins, nil
}

// Telemetry returns the latest telemetry of the vehicle
func (v *API) Telemetry(vin string) (Telemetry, error) {
	var res Telemetry
	err := v.getJSON(fmt.Sprintf("%s/accounts/vehicles/%s/telemetries/latest", BaseURL, vin), &res)
	return res, err
}
