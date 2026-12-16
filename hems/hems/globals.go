package hems

import "github.com/evcc-io/evcc/api"

// Dimmed reports nil without HEMS or statement (see api.HEMS).
func Dimmed(hems api.HEMS) *bool {
	if hems == nil {
		return nil
	}

	return hems.Dimmed()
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
