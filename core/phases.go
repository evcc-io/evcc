package core

import "github.com/evcc-io/evcc/api"

// phaseCurrents returns the meter's phase currents getter or nil. Single phase meters are reported as L1.
func phaseCurrents(meter any) func() (float64, float64, float64, error) {
	if m, ok := api.Cap[api.PhaseCurrents](meter); ok {
		return m.Currents
	}
	if m, ok := api.Cap[api.MeterCurrent](meter); ok {
		return singlePhase(m.Current)
	}
	return nil
}

// phaseVoltages returns the meter's phase voltages getter or nil. Single phase meters are reported as L1.
func phaseVoltages(meter any) func() (float64, float64, float64, error) {
	if m, ok := api.Cap[api.PhaseVoltages](meter); ok {
		return m.Voltages
	}
	if m, ok := api.Cap[api.MeterVoltage](meter); ok {
		return singlePhase(m.Voltage)
	}
	return nil
}

func singlePhase(g func() (float64, error)) func() (float64, float64, float64, error) {
	return func() (float64, float64, float64, error) {
		f, err := g()
		return f, 0, 0, err
	}
}
