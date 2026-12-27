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

// dutyCycleLogSuffix returns the " (duty cycle: x%)" log suffix for a charge current limit,
// or an empty string if a duty cycle is not meaningful for this loadpoint.
//
// The IEC 61851-1 control pilot only exists on EVSE-to-vehicle connections:
//   - heating devices (heat pumps, heating elements, SG Ready) and other integrated devices
//     have no vehicle and no control pilot, their "current" is just a power setpoint
//   - below 6A the standard defines no duty cycle (0 means "not charging", not "0%")
//
// For all other chargers the value is what the vehicle sees on the pilot line, even if the
// wallbox is controlled via a fieldbus or cloud protocol, because it generates the PWM itself.
func (lp *Loadpoint) dutyCycleLogSuffix(current float64) string {
	if current < 6 ||
		lp.chargerHasFeature(api.Heating) ||
		lp.chargerHasFeature(api.IntegratedDevice) ||
		lp.chargerHasFeature(api.SwitchDevice) {
		return ""
	}

	return fmt.Sprintf(" (duty cycle: %.1f%%)", currentToDutyCycle(current))
}
