package tesla

import (
	"fmt"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
)

type Provider struct {
	dataG      func() (*VehicleData, error)
	wakeup     func() error
	noLocation func() bool
}

func NewProvider(api *API, vin string, cache time.Duration) *Provider {
	impl := &Provider{
		dataG: util.Cached(func() (*VehicleData, error) {
			res, err := api.VehicleData(vin)
			return res, apiError(err)
		}, cache),
		wakeup: func() error {
			return apiError(api.WakeUp(vin))
		},
		noLocation: api.noLocation.Load,
	}
	return impl
}

// Soc implements the api.Vehicle interface
func (v *Provider) Soc() (float64, error) {
	res, err := v.dataG()
	if err != nil {
		return 0, err
	}
	return float64(res.Response.ChargeState.UsableBatteryLevel), nil
}

var _ api.ChargeState = (*Provider)(nil)

// Status implements the api.ChargeState interface
func (v *Provider) Status() (api.ChargeStatus, error) {
	status := api.StatusA // disconnected
	res, err := v.dataG()
	if err != nil {
		return status, err
	}

	switch res.Response.ChargeState.ChargingState {
	case "Stopped", "NoPower", "Complete":
		status = api.StatusB
	case "Charging":
		status = api.StatusC
	}

	return status, nil
}

var _ api.ChargeRater = (*Provider)(nil)

// ChargedEnergy implements the api.ChargeRater interface
func (v *Provider) ChargedEnergy() (float64, error) {
	res, err := v.dataG()
	if err != nil {
		return 0, err
	}
	return res.Response.ChargeState.ChargeEnergyAdded, nil
}

var _ api.VehicleRange = (*Provider)(nil)

// Range implements the api.VehicleRange interface
func (v *Provider) Range() (int64, error) {
	res, err := v.dataG()
	if err != nil {
		return 0, err
	}
	// miles to km
	return int64(kmPerMile * res.Response.ChargeState.BatteryRange), nil
}

var _ api.VehicleOdometer = (*Provider)(nil)

const kmPerMile = 1.609344

// Odometer implements the api.VehicleOdometer interface
func (v *Provider) Odometer() (float64, error) {
	res, err := v.dataG()
	if err != nil {
		return 0, err
	}
	// miles to km
	return kmPerMile * res.Response.VehicleState.Odometer, nil
}

var _ api.VehicleClimater = (*Provider)(nil)

// Climater implements the api.VehicleClimater interface
func (v *Provider) Climater() (bool, error) {
	res, err := v.dataG()
	if err != nil {
		return false, err
	}
	// battery heating draws power without cabin climate being active
	climate := res.Response.ClimateState
	return climate.IsPreconditioning || climate.BatteryHeater, nil
}

var _ api.VehiclePosition = (*Provider)(nil)

// Position implements the api.VehiclePosition interface
func (v *Provider) Position() (float64, float64, error) {
	res, err := v.dataG()
	if err != nil {
		return 0, 0, err
	}
	// position missing without location_data endpoint or location scope
	if res.Response.DriveState.Latitude == 0 && res.Response.DriveState.Longitude == 0 {
		if v.noLocation() {
			return 0, 0, fmt.Errorf("%w: grant the vehicle_location scope to your Fleet API app", api.ErrNotAvailable)
		}
		return 0, 0, api.ErrNotAvailable
	}
	return res.Response.DriveState.Latitude, res.Response.DriveState.Longitude, nil
}

var _ api.SocLimiter = (*Provider)(nil)

// GetLimitSoc implements the api.SocLimiter interface
func (v *Provider) GetLimitSoc() (int64, error) {
	res, err := v.dataG()
	if err != nil {
		return 0, err
	}
	return int64(res.Response.ChargeState.ChargeLimitSoc), nil
}

var _ api.Resurrector = (*Provider)(nil)

// WakeUp implements the api.Resurrector interface
func (v *Provider) WakeUp() error {
	return v.wakeup()
}
