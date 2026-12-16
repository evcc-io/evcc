package hems

import "github.com/evcc-io/evcc/api"

// Dimmed reports nil without HEMS, else whether a consumption limit is active.
func Dimmed(hems api.HEMS) *bool {
	if hems == nil {
		return nil
	}

	return new(hems.MaxConsumptionPower() != nil)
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
