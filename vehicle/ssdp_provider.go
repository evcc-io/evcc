package vehicle

import (
	"strings"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	stellantis "github.com/fwelvering/stellantis-ssdp"
)

// ssdpProvider provides the vehicle data of the Stellantis "2.0" apps
type ssdpProvider struct {
	statusG func() (stellantis.Telemetry, error)
	reset   func()

	log      *util.Logger
	wake     func() error
	expiry   time.Duration
	interval time.Duration

	mu       sync.Mutex
	lastWake time.Time
	waking   bool
}

// newSSDPProvider creates a vehicle api provider. With wake, the vehicle is woken up while it is plugged in
// and its telemetry is older than expiry, at most once per cache interval.
func newSSDPProvider(log *util.Logger, client *stellantis.API, vin string, cache, expiry time.Duration, wake func() error) *ssdpProvider {
	impl := &ssdpProvider{
		log:      log,
		wake:     wake,
		expiry:   expiry,
		interval: cache,
	}

	c := util.ResettableCached(func() (stellantis.Telemetry, error) {
		res, err := client.Telemetry(vin)
		if err == nil {
			impl.refresh(res)
		}
		return res, err
	}, cache)

	impl.statusG, impl.reset = c.Get, c.Reset

	return impl
}

// refresh wakes the vehicle up if its telemetry is stale while it is plugged in
func (v *ssdpProvider) refresh(res stellantis.Telemetry) {
	if v.wake == nil {
		return
	}

	e, ok := res.Electric()
	if !ok {
		return
	}

	charging := e.Extension.Electric.Charging
	if !charging.Plugged || strings.EqualFold(charging.Status, "Finished") || time.Since(res.UpdatedAt) < v.expiry {
		return
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if v.waking || time.Since(v.lastWake) < v.interval {
		return
	}
	v.waking, v.lastWake = true, time.Now()

	// the next poll gets the fresh telemetry
	go func() {
		err := v.wake()

		v.mu.Lock()
		v.waking = false
		v.mu.Unlock()

		if err != nil {
			v.log.ERROR.Printf("wake up: %v", err)
			return
		}

		v.reset()
	}()
}

// electric returns the traction battery of the vehicle
func (v *ssdpProvider) electric() (stellantis.Energy, error) {
	res, err := v.statusG()
	if err != nil {
		return stellantis.Energy{}, err
	}

	e, ok := res.Electric()
	if !ok {
		return stellantis.Energy{}, api.ErrNotAvailable
	}

	return e, nil
}

var _ api.Battery = (*ssdpProvider)(nil)

// Soc implements the api.Vehicle interface
func (v *ssdpProvider) Soc() (float64, error) {
	e, err := v.electric()
	return e.Level, err
}

var _ api.VehicleRange = (*ssdpProvider)(nil)

// Range implements the api.VehicleRange interface
func (v *ssdpProvider) Range() (int64, error) {
	e, err := v.electric()
	return int64(e.Autonomy), err
}

var _ api.VehicleOdometer = (*ssdpProvider)(nil)

// Odometer implements the api.VehicleOdometer interface
func (v *ssdpProvider) Odometer() (float64, error) {
	res, err := v.statusG()
	return res.Vehicle.Odometer.Mileage, err
}

var _ api.ChargeState = (*ssdpProvider)(nil)

// Status implements the api.ChargeState interface
func (v *ssdpProvider) Status() (api.ChargeStatus, error) {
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

var _ api.VehicleClimater = (*ssdpProvider)(nil)

// Climater implements the api.VehicleClimater interface
func (v *ssdpProvider) Climater() (bool, error) {
	res, err := v.statusG()
	if err != nil {
		return false, err
	}

	return strings.EqualFold(res.Vehicle.Preconditioning.AirConditioning.Status, "Enabled"), nil
}

var _ api.VehiclePosition = (*ssdpProvider)(nil)

// Position implements the api.VehiclePosition interface
func (v *ssdpProvider) Position() (float64, float64, error) {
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
