package hems

import "github.com/evcc-io/evcc/api"

// MinConsumptionLimit is the lowest consumption limit a HEMS may be configured with.
// §14a EnWG guarantees controllable consumption devices at least 4.2 kW (BNetzA BK6-22-300).
const MinConsumptionLimit = 4200.0

// Dimmed reports nil until MaxConsumptionPower is known (see api.HEMS).
func Dimmed(hems api.HEMS) *bool {
	if hems == nil {
		return nil
	}

	dimmed := hems.MaxConsumptionPower()
	if dimmed == nil {
		return nil
	}

	return new(*dimmed > 0)
}

func Curtailed(hems api.HEMS) *bool {
	if hems == nil {
		return nil
	}

	if percent := hems.CurtailedPercent(); percent != nil {
		return new(*percent < 100)
	}

	return nil
}
