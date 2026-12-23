package mercedes

import (
	"math"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/vehicle/mercedes/pb"
)

type Provider struct {
	dataG func() (*pb.VehicleStatusUpdate, error)
}

func NewProvider(api *API, vin string, cache time.Duration) *Provider {
	impl := &Provider{
		dataG: util.Cached(func() (*pb.VehicleStatusUpdate, error) {
			return api.Update(vin)
		}, cache),
	}
	return impl
}

// isValid reports whether an attribute holds a current value. Zero is omitted on the wire,
// without metadata it cannot be told from a missing value.
func isValid[T comparable](value T, metadata *pb.Metadata) bool {
	var zero T
	return metadata.GetStatus() == pb.AttributeStatus_VALUE_VALID && (metadata != nil || value != zero)
}

// Soc implements the api.Vehicle interface
func (v *Provider) Soc() (float64, error) {
	res, err := v.dataG()
	if err != nil {
		return 0, err
	}

	soc := res.GetSoc()
	if !isValid(soc.GetValue(), soc.GetMetadata()) {
		return 0, api.ErrNotAvailable
	}

	return float64(soc.GetValue()), nil
}

var _ api.VehicleRange = (*Provider)(nil)

// Range implements the api.VehicleRange interface
func (v *Provider) Range() (int64, error) {
	res, err := v.dataG()
	if err != nil {
		return 0, err
	}

	rng := res.GetRangeelectric()
	if !isValid(rng.GetValue(), rng.GetMetadata()) {
		return 0, api.ErrNotAvailable
	}

	return rng.GetValue(), nil
}

var _ api.VehicleOdometer = (*Provider)(nil)

// Odometer implements the api.VehicleOdometer interface
func (v *Provider) Odometer() (float64, error) {
	res, err := v.dataG()
	if err != nil {
		return 0, err
	}

	odo := res.GetOdo()
	if !isValid(odo.GetValue(), odo.GetMetadata()) {
		return 0, api.ErrNotAvailable
	}

	// always km, the distance unit only describes the display
	return float64(odo.GetValue()), nil
}

var _ api.SocLimiter = (*Provider)(nil)

// GetLimitSoc implements the api.SocLimiter interface
func (v *Provider) GetLimitSoc() (int64, error) {
	res, err := v.dataG()
	if err != nil {
		return 0, err
	}

	if limit := res.GetMaxSoc(); isValid(limit.GetValue(), limit.GetMetadata()) {
		return limit.GetValue(), nil
	}

	// some models only report the limit per charge program
	selected, programs := res.GetSelectedChargeProgram(), res.GetChargePrograms()
	if !isValid(selected.GetValue(), selected.GetMetadata()) || programs.GetMetadata().GetStatus() != pb.AttributeStatus_VALUE_VALID {
		return 0, api.ErrNotAvailable
	}

	for _, p := range programs.GetValue() {
		if p.GetChargeProgram() == selected.GetValue() && p.GetMaxSoc() > 0 {
			return int64(p.GetMaxSoc()), nil
		}
	}

	return 0, api.ErrNotAvailable
}

var _ api.ChargeState = (*Provider)(nil)

// Status implements the api.ChargeState interface
func (v *Provider) Status() (api.ChargeStatus, error) {
	res, err := v.dataG()
	if err != nil {
		return api.StatusNone, err
	}

	status := res.GetChargingstatus()
	if !isValid(status.GetValue(), status.GetMetadata()) {
		return api.StatusNone, api.ErrNotAvailable
	}

	switch status.GetValue() {
	case pb.ChargingStatus_CHARGING,
		pb.ChargingStatus_SLOW_CHARGING,
		pb.ChargingStatus_FAST_CHARGING,
		pb.ChargingStatus_SLOW_CHARGING_AFTER_REACHING_TRIP_TARGET,
		pb.ChargingStatus_CHARGING_AFTER_REACHING_TRIP_TARGET,
		pb.ChargingStatus_FAST_CHARGING_AFTER_REACHING_TRIP_TARGET,
		pb.ChargingStatus_AC_CHARGING_ACTIVE,
		pb.ChargingStatus_DC_CHARGING_ACTIVE:
		return api.StatusC, nil
	case pb.ChargingStatus_END_OF_CHARGE,
		pb.ChargingStatus_CHARGE_BREAK,
		pb.ChargingStatus_CHARGING_ERROR,
		pb.ChargingStatus_DISCHARGING,
		pb.ChargingStatus_NO_CHARGING,
		pb.ChargingStatus_COMMUNICATION_WITH_EVSE_ACTIVE_NO_ENERGY_FLOW,
		pb.ChargingStatus_SOH_BATTERY_CALIBRATION_ACTIVE:
		return api.StatusB, nil
	case pb.ChargingStatus_CHARGE_CABLE_UNPLUGGED:
		return api.StatusA, nil
	default:
		return api.StatusNone, api.ErrNotAvailable
	}
}

var _ api.VehicleClimater = (*Provider)(nil)

// Climater implements the api.VehicleClimater interface
func (v *Provider) Climater() (bool, error) {
	res, err := v.dataG()
	if err != nil {
		return false, err
	}

	// preconditioning is reported by two attributes, either one set means active
	now, active := res.GetPrecondNow(), res.GetPrecondActive()
	nowValid, activeValid := isValid(now.GetValue(), now.GetMetadata()), isValid(active.GetValue(), active.GetMetadata())
	if !nowValid && !activeValid {
		return false, api.ErrNotAvailable
	}

	return nowValid && now.GetValue() == pb.PrecondNow_ACTIVE || activeValid && active.GetValue(), nil
}

var _ api.VehiclePosition = (*Provider)(nil)

// Position implements the api.VehiclePosition interface
func (v *Provider) Position() (float64, float64, error) {
	res, err := v.dataG()
	if err != nil {
		return 0, 0, err
	}

	lat, long := res.GetPositionLat(), res.GetPositionLong()
	if !isValid(lat.GetValue(), lat.GetMetadata()) || !isValid(long.GetValue(), long.GetMetadata()) {
		return 0, 0, api.ErrNotAvailable
	}

	for _, f := range []float64{lat.GetValue(), long.GetValue()} {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, 0, api.ErrNotAvailable
		}
	}

	return lat.GetValue(), long.GetValue(), nil
}
