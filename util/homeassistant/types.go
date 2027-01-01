package homeassistant

import (
	"fmt"
	"slices"
	"strings"
)

type ServiceDomainResponse struct {
	Domain   string         `json:"domain"`
	Services map[string]any `json:"services"`
}

type StateResponse struct {
	EntityId   string `json:"entity_id"`
	State      string `json:"state"`
	Attributes struct {
		UnitOfMeasurement string `json:"unit_of_measurement"`
		DeviceClass       string `json:"device_class"`
		FriendlyName      string `json:"friendly_name"`
	} `json:"attributes"`
}

// unsupportedPerEnergyUnits would be off by a factor since rates are expected in main currency unit or grams
var unsupportedPerEnergyUnits = []string{"", "ct", "c", "cent", "cents", "¢", "p", "Rp", "öre", "øre", "kg"}

func unsupportedPerEnergyUnit(unit string) bool {
	return slices.ContainsFunc(unsupportedPerEnergyUnits, func(s string) bool {
		return strings.EqualFold(s, unit)
	}) || strings.HasPrefix(strings.ToLower(unit), "kgco2")
}

func (state StateResponse) scale() (float64, error) {
	// price or CO2 per energy, scaled to per kWh
	if unit, energy, ok := strings.Cut(state.Attributes.UnitOfMeasurement, "/"); ok && strings.HasSuffix(energy, "Wh") {
		if unsupportedPerEnergyUnit(unit) {
			return 0, fmt.Errorf("invalid unit '%s', use main currency unit or grams", state.Attributes.UnitOfMeasurement)
		}

		switch energy {
		case "Wh":
			return 1e3, nil
		case "kWh":
			return 1, nil
		case "MWh":
			return 1e-3, nil
		default:
			return 0, fmt.Errorf("invalid unit '%s'", state.Attributes.UnitOfMeasurement)
		}
	}

	if unit, ok := strings.CutSuffix(state.Attributes.UnitOfMeasurement, "W"); ok {
		switch unit {
		case "":
		case "k":
			return 1e3, nil
		default:
			return 0, fmt.Errorf("invalid unit '%s'", state.Attributes.UnitOfMeasurement)
		}
	} else if unit, ok := strings.CutSuffix(state.Attributes.UnitOfMeasurement, "Wh"); ok {
		switch unit {
		case "":
			return 1e-3, nil
		case "k":
		case "M":
			return 1e3, nil
		default:
			return 0, fmt.Errorf("invalid unit '%s'", state.Attributes.UnitOfMeasurement)
		}
	}
	return 1, nil
}

// toCelsius converts a temperature value with the given Home Assistant unit to °C
func toCelsius(value float64, unit string) (float64, error) {
	switch unit {
	case "", "°C":
		return value, nil
	case "°F":
		return (value - 32) * 5 / 9, nil
	case "K":
		return value - 273.15, nil
	default:
		return 0, fmt.Errorf("invalid temperature unit '%s'", unit)
	}
}
