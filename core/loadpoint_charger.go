package core

import (
	"fmt"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
)

// chargerHasFeature checks availability of charger feature
func (lp *Loadpoint) chargerHasFeature(f api.Feature) bool {
	return hasFeature(lp.charger, f)
}

// publishChargerFeature publishes availability of charger features
func (lp *Loadpoint) publishChargerFeature(f api.Feature) {
	lp.publish(keys.ChargerFeature+f.String(), lp.chargerHasFeature(f))
}

// dutyCycleLogSuffix returns the nominal control pilot duty cycle for logging the current limit, chargers may round differently.
// Empty for devices without control pilot and below 6A, where IEC 61851-1 defines none.
func (lp *Loadpoint) dutyCycleLogSuffix(current float64) string {
	if current < 6 ||
		lp.chargerHasFeature(api.Heating) ||
		lp.chargerHasFeature(api.IntegratedDevice) ||
		lp.chargerHasFeature(api.SwitchDevice) {
		return ""
	}

	return fmt.Sprintf(" (nominal duty cycle: %.1f%%)", currentToDutyCycle(current))
}
