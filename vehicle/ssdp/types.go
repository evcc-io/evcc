package ssdp

import (
	"strings"
	"time"
)

// Telemetry is the latest telemetry of a vehicle
type Telemetry struct {
	UpdatedAt time.Time `json:"updatedAt"`
	Vehicle   struct {
		Location struct {
			Geometry struct {
				Coordinates []float64 // longitude, latitude
			}
		}
		Energies []Energy
		Odometer struct {
			Mileage float64
		}
		Preconditioning struct {
			AirConditioning struct {
				Status string
			}
		}
	}
}

// Energy is an energy storage of the vehicle, the traction battery or the fuel tank
type Energy struct {
	Type      string // Electric, Fuel
	Level     float64
	Autonomy  float64
	Extension struct {
		Electric struct {
			Charging struct {
				Plugged bool
				Status  string // Disconnected, InProgress, Failure, Stopped, Finished
			}
		}
	}
}

// Electric returns the traction battery
func (t Telemetry) Electric() (Energy, bool) {
	for _, e := range t.Vehicle.Energies {
		if strings.EqualFold(e.Type, "Electric") {
			return e, true
		}
	}

	return Energy{}, false
}
