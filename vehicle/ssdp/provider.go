package ssdp

import (
	"strings"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
)

// Provider is an api.Vehicle implementation for cars of the Stellantis "2.0" apps
type Provider struct {
	statusG func() (Telemetry, error)
}

// NewProvider creates a vehicle api provider
func NewProvider(api *API, vin string, cache time.Duration) *Provider {
	return &Provider{
		statusG: util.Cached(func() (Telemetry, error) {
			return api.Telemetry(vin)
		}, cache),
	}
}

// electric returns the traction battery of the vehicle
func (v *Provider) electric() (Energy, error) {
	res, err := v.statusG()
	if err != nil {
		return Energy{}, err
	}

	e, ok := res.Electric()
	if !ok {
		return Energy{}, api.ErrNotAvailable
	}

	return e, nil
}

var _ api.Battery = (*Provider)(nil)

// Soc implements the api.Vehicle interface
func (v *Provider) Soc() (float64, error) {
	e, err := v.electric()
	return e.Level, err
}

var _ api.VehicleRange = (*Provider)(nil)

// Range implements the api.VehicleRange interface
func (v *Provider) Range() (int64, error) {
	e, err := v.electric()
	return int64(e.Autonomy), err
}

var _ api.VehicleOdometer = (*Provider)(nil)

// Odometer implements the api.VehicleOdometer interface
func (v *Provider) Odometer() (float64, error) {
	res, err := v.statusG()
	return res.Vehicle.Odometer.Mileage, err
}

var _ api.ChargeState = (*Provider)(nil)

// Status implements the api.ChargeState interface
func (v *Provider) Status() (api.ChargeStatus, error) {
	e, err := v.electric()
	if err != nil {
		return api.StatusNone, err
	}

	charging := e.Extension.Electric.Charging

	switch {
	case !charging.Plugged:
		return api.StatusA, nil
	case strings.EqualFold(charging.Status, "InProgress"):
		return api.StatusC, nil
	default:
		return api.StatusB, nil
	}
}

var _ api.VehicleClimater = (*Provider)(nil)

// Climater implements the api.VehicleClimater interface
func (v *Provider) Climater() (bool, error) {
	res, err := v.statusG()
	if err != nil {
		return false, err
	}

	return strings.EqualFold(res.Vehicle.Preconditioning.AirConditioning.Status, "Enabled"), nil
}

var _ api.VehiclePosition = (*Provider)(nil)

// Position implements the api.VehiclePosition interface
func (v *Provider) Position() (float64, float64, error) {
	res, err := v.statusG()
	if err != nil {
		return 0, 0, err
	}

	coord := res.Vehicle.Location.Geometry.Coordinates
	if len(coord) < 2 {
		return 0, 0, api.ErrNotAvailable
	}

	return coord[1], coord[0], nil
}
