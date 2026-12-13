package mercedes

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/transport"
	"github.com/evcc-io/evcc/vehicle/mercedes/pb"
	"golang.org/x/oauth2"
	"google.golang.org/protobuf/proto"
)

// widgetUsecase is required by the widget api, requests without it are rejected
const widgetUsecase = "widget_tank"

// API is an api.Vehicle implementation for Mercedes-Benz cars
type API struct {
	region   string
	log      *util.Logger
	identity *Identity
	*request.Helper
}

func NewAPI(log *util.Logger, identity *Identity) *API {
	client := request.NewHelper(log)

	client.Transport = &transport.Decorator{
		Base: &oauth2.Transport{
			Source: identity,
			Base:   client.Transport,
		},
		Decorator: defaultHeaders(mbheaders(false, identity.region)),
	}

	return &API{
		Helper:   client,
		region:   identity.region,
		log:      log,
		identity: identity,
	}
}

func (v *API) Vehicles() ([]string, error) {
	var res VehiclesResponse

	url := fmt.Sprintf("%s/v2/vehicles", getBffUri(v.region))

	err := v.GetJSON(url, &res)
	if err != nil {
		return nil, err
	}

	all := res.AssignedVehicles
	for _, f := range res.Fleets {
		all = append(all, f.BookedVehicles...)
	}

	var vehicles []string
	for _, v := range all {
		if len(v.Vin) > 0 {
			vehicles = append(vehicles, v.Vin)
		} else {
			vehicles = append(vehicles, v.Fin)
		}
	}

	return vehicles, err
}

// Update returns the status update of the vehicle from the push api and falls back to the widget api
func (v *API) Update(vin string) (*pb.VehicleStatusUpdate, error) {
	res, err := v.Push(vin)
	if err != nil {
		v.log.DEBUG.Printf("%v, using widget api", err)
		return v.Status(vin)
	}

	return res, nil
}

// Status returns the status update of the vehicle from the widget api. It only holds a few attributes.
func (v *API) Status(vin string) (*pb.VehicleStatusUpdate, error) {
	// the attributes depend on the os, only android gets the charging status. An unsupported os is rejected with 400.
	res, err := v.status(vin, map[string]string{
		"Ris-Os-Name":    "android",
		"Ris-Os-Version": "14",
	})

	if se, ok := errors.AsType[*request.StatusError](err); ok && se.HasStatus(http.StatusBadRequest) {
		v.log.DEBUG.Printf("widget api: %v, retrying as ios", err)
		return v.status(vin, nil)
	}

	return res, err
}

func (v *API) status(vin string, headers map[string]string) (*pb.VehicleStatusUpdate, error) {
	uri := fmt.Sprintf("%s/v1/vehicle/%s/vehicleattributes?usecase=%s", getWidgetUri(v.region), vin, widgetUsecase)

	req, err := request.New(http.MethodGet, uri, nil, headers)
	if err != nil {
		return nil, err
	}

	data, err := v.DoBody(req)
	if err != nil {
		return nil, err
	}

	var res pb.VehicleStatusUpdate
	if err := proto.Unmarshal(data, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// Push returns the full update of the vehicle from the push api
func (v *API) Push(vin string) (*pb.VehicleStatusUpdate, error) {
	updates, err := v.identity.updatesG()
	if err != nil {
		return nil, err
	}

	// the push api keys by uppercase vin
	update, ok := updates[strings.ToUpper(strings.TrimSpace(vin))]
	if !ok {
		return nil, errors.New("push: missing vehicle")
	}

	// a partial update only holds changed attributes
	if !update.GetFullUpdate() {
		return nil, errors.New("push: partial update")
	}

	return update, nil
}
