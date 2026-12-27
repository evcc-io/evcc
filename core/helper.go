package core

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util/config"
)

// maxSitePower bounds site powers like household demand, solar production and the grid
// export limit. Input above it is broken: the optimizer cannot build a model from it.
const maxSitePower = 1e6 // W

var (
	status   = map[bool]string{false: "disable", true: "enable"}
	presence = map[bool]string{false: "✗", true: "✓"}
)

// currentToDutyCycle converts a commanded charge current to the IEC 61851-1
// control pilot PWM duty cycle percentage that encodes it.
// Valid for 6-51A (duty% = current/0.6) and 51-80A (duty% = current/2.5 + 64).
// Currents below 6A have no standard representation (charger-specific "X1" state).
func currentToDutyCycle(current float64) float64 {
	switch {
	case current <= 0:
		return 0
	case current <= 51:
		return current / 0.6
	case current <= 80:
		// 51-52.5A cannot be encoded, 85% signals 51A
		return max(85, current/2.5+64)
	default:
		return 96 // reserved / out of standard range
	}
}

// printPtr returns a string representation of a pointer value
func printPtr[T any](format string, v *T) string {
	if v == nil {
		return "<nil>"
	}
	return fmt.Sprintf(format, *v)
}

func ptrValueEqual[T comparable](a, b *T) bool {
	if (a == nil) != (b == nil) {
		return false
	}

	return a == nil && b == nil || (*a) == (*b)
}

// hasFeature returns true if features are supported and given feature present
func hasFeature(a any, f api.Feature) bool {
	c, ok := api.Cap[api.FeatureDescriber](a)
	return ok && slices.Contains(c.Features(), f)
}

// deviceProperties returns the common device data for the given reference
func deviceProperties[T any](dev config.Device[T]) config.Properties {
	if d, ok := dev.(config.ConfigurableDevice[T]); ok {
		return d.Properties()
	}
	return config.Properties{}
}

// deviceTitleOrName returns device title or name
func deviceTitleOrName[T any](dev config.Device[T]) string {
	return cmp.Or(deviceProperties(dev).Title, dev.Config().Name)
}

// circuitMaxPower returns a circuits power limit
func circuitMaxPower(circuit api.Circuit) float64 {
	if circuit == nil {
		return 0
	}

	return circuit.GetMaxPower()
}

// circuitChainMaxPower returns the lowest power limit incl. HEMS limit along the circuit chain, 0 if none is set
func circuitChainMaxPower(circuit api.Circuit) float64 {
	var res float64
	for c := circuit; c != nil; c = c.GetParent() {
		if p := c.EffectiveMaxPower(); p > 0 && (res == 0 || p < res) {
			res = p
		}
	}
	return res
}

// nonZeroEnergy reports a zero lifetime energy reading as api.ErrNotAvailable.
func nonZeroEnergy(f float64, err error) (float64, error) {
	if err == nil && f == 0 {
		return 0, api.ErrNotAvailable
	}
	return f, err
}

// validateExportLimit rejects a grid export limit outside 0 to maxSitePower, e.g. a negative
// feed-in cap from a HEMS. Zero means unset.
func validateExportLimit(p float64) error {
	if p < 0 || p > maxSitePower {
		return fmt.Errorf("invalid grid export limit: %.4gW", p)
	}
	return nil
}
