package coordinator

import (
	"slices"
	"sync"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/util"
)

// Coordinator coordinates vehicle access between loadpoints
type Coordinator struct {
	mu       sync.RWMutex
	log      *util.Logger
	vehicles []api.Vehicle
	tracked  map[api.Vehicle]loadpoint.API
}

// New creates a coordinator for a set of vehicles
func New(log *util.Logger, vehicles []api.Vehicle) *Coordinator {
	return &Coordinator{
		log:      log,
		vehicles: vehicles,
		tracked:  make(map[api.Vehicle]loadpoint.API),
	}
}

// GetVehicles returns the list of all vehicles
func (c *Coordinator) GetVehicles(availableOnly bool) []api.Vehicle {
	c.mu.RLock()
	defer c.mu.RUnlock()

	res := make([]api.Vehicle, 0, len(c.vehicles))
	for _, v := range c.vehicles {
		if _, tracked := c.tracked[v]; !availableOnly || availableOnly && !tracked {
			res = append(res, v)
		}
	}

	return res
}

// Owner returns the loadpoint that currently owns the vehicle
func (c *Coordinator) Owner(vehicle api.Vehicle) loadpoint.API {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if owner, ok := c.tracked[vehicle]; ok {
		return owner
	}

	return nil
}

// Add adds a vehicle to the coordinator
func (c *Coordinator) Add(vehicle api.Vehicle) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.vehicles = append(c.vehicles, vehicle)
}

// Delete removes a vehicle from the coordinator
func (c *Coordinator) Delete(vehicle api.Vehicle) {
	c.mu.Lock()

	for i, v := range c.vehicles {
		if v == vehicle {
			c.vehicles = append(c.vehicles[:i], c.vehicles[i+1:]...)

			if o, ok := c.tracked[vehicle]; ok {
				// defer call to SetVehicle to avoid deadlock on c.mu
				defer func(o loadpoint.API) {
					o.SetVehicle(nil)
				}(o)
			}
			delete(c.tracked, vehicle)

			break
		}
	}

	// unlock before deferred SetVehicle executes a this will round-trip back here
	c.mu.Unlock()
}

// Replace swaps a vehicle instance and hands the new one to the owner of the old one
func (c *Coordinator) Replace(old, vehicle api.Vehicle) {
	if vehicle == nil {
		c.Delete(old)
		return
	}

	c.mu.Lock()

	if i := slices.Index(c.vehicles, old); i >= 0 {
		c.vehicles[i] = vehicle
	} else if !slices.Contains(c.vehicles, vehicle) {
		c.vehicles = append(c.vehicles, vehicle)
	}

	if o, ok := c.tracked[old]; ok {
		// keep the vehicle reserved for its owner until SetVehicle has run
		c.tracked[vehicle] = o
		delete(c.tracked, old)

		// defer call to SetVehicle to avoid deadlock on c.mu
		defer o.SetVehicle(vehicle)
	}

	// unlock before deferred SetVehicle executes as this will round-trip back here
	c.mu.Unlock()
}

func (c *Coordinator) acquire(owner loadpoint.API, vehicle api.Vehicle) {
	c.mu.Lock()

	if o, ok := c.tracked[vehicle]; ok && o != owner {
		// defer call to SetVehicle to avoid deadlock on c.mu
		defer func(o loadpoint.API) {
			o.SetVehicle(nil)
		}(o)
	}
	c.tracked[vehicle] = owner

	// unlock before deferred SetVehicle executes a this will round-trip back here
	c.mu.Unlock()
}

func (c *Coordinator) release(vehicle api.Vehicle) {
	c.mu.Lock()
	defer c.mu.Unlock()

	delete(c.tracked, vehicle)
}

// availableDetectibleVehicles is the list of vehicles that are currently not
// associated to another loadpoint and have a status api that allows for detection
func (c *Coordinator) availableDetectibleVehicles(owner loadpoint.API) []api.Vehicle {
	var res []api.Vehicle

	c.mu.RLock()
	defer c.mu.RUnlock()

	for _, vv := range c.vehicles {
		// status api available
		if api.HasCap[api.ChargeState](vv) && !slices.Contains(vv.Features(), api.AutodetectDisabled) {
			// available or associated to current loadpoint
			if o, ok := c.tracked[vv]; o == owner || !ok {
				res = append(res, vv)
			}
		}
	}

	return res
}

// identifyVehicleByStatus finds active vehicle by charge state
func (c *Coordinator) identifyVehicleByStatus(available []api.Vehicle, lpStatus api.ChargeStatus) api.Vehicle {
	var exactMatch api.Vehicle
	var approximateMatches []api.Vehicle

	c.mu.RLock()
	defer c.mu.RUnlock()

	site := SiteLocation()

	for _, vehicle := range available {
		if vs, ok := api.Cap[api.ChargeState](vehicle); ok {
			status, err := vs.Status()
			if err != nil {
				if !loadpoint.AcceptableError(err) {
					c.log.ERROR.Println("vehicle status:", err)
				}
				continue
			}

			c.log.DEBUG.Printf("vehicle status: %s (%s)", status, vehicle.GetTitle())

			// vehicle is plugged or charging and has the same state as the charger, so it should be the right one
			if status == api.StatusB || status == api.StatusC {
				// plugged in somewhere else
				if site != nil && c.away(vehicle, *site) {
					continue
				}

				if status == lpStatus {
					if exactMatch != nil {
						c.log.WARN.Println("vehicle status: >1 matches, giving up")
						return nil
					}

					exactMatch = vehicle
				} else {
					// vehicle is plugged or charging, so it should be the right one if there is no exact match
					approximateMatches = append(approximateMatches, vehicle)
				}
			}
		}
	}

	if exactMatch != nil {
		return exactMatch
	}
	if len(approximateMatches) == 1 {
		return approximateMatches[0]
	}
	if len(approximateMatches) > 1 {
		c.log.WARN.Println("vehicle status: >1 matches, giving up")
	}

	return nil
}
