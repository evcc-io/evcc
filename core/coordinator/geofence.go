package coordinator

import (
	"math"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/db/settings"
)

// siteRadius is the distance in m up to which a vehicle counts as being at the site
const siteRadius = 100

// SiteLocation returns the configured site location, nil if not set
func SiteLocation() *types.Location {
	var loc types.Location
	if err := settings.Json(keys.Location, &loc); err != nil {
		return nil
	}
	return &loc
}

// away returns true if the vehicle reports a position outside the site radius.
// Vehicles without a usable position are not away.
func (c *Coordinator) away(vehicle api.Vehicle, site types.Location) bool {
	vp, ok := api.Cap[api.VehiclePosition](vehicle)
	if !ok {
		return false
	}

	lat, lon, err := vp.Position()
	if err != nil {
		c.log.DEBUG.Printf("vehicle position: %v (%s)", err, vehicle.GetTitle())
		return false
	}

	// vehicles without a fix report 0/0
	if lat == 0 && lon == 0 {
		return false
	}

	d := distance(site, types.Location{Lat: lat, Lon: lon})
	c.log.DEBUG.Printf("vehicle distance: %.0fm (%s)", d, vehicle.GetTitle())

	return d > siteRadius
}

// distance returns the great-circle distance in m (haversine)
func distance(a, b types.Location) float64 {
	const earthRadius = 6371e3 // m

	rad := func(deg float64) float64 { return deg * math.Pi / 180 }

	dLat := rad(b.Lat - a.Lat)
	dLon := rad(b.Lon - a.Lon)

	h := math.Pow(math.Sin(dLat/2), 2) + math.Cos(rad(a.Lat))*math.Cos(rad(b.Lat))*math.Pow(math.Sin(dLon/2), 2)

	// rounding can push h past 1 for antipodes
	return 2 * earthRadius * math.Asin(math.Sqrt(min(h, 1)))
}
