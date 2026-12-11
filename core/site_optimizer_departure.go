package core

import (
	"math"
	"time"

	"github.com/evcc-io/evcc/tariff"
)

// departureHalfLife is the departure assumption for a connected vehicle: it leaves
// within 24h with a 50% chance, at a constant rate
const departureHalfLife = 24 * time.Hour

// departureProfile returns the probability that a vehicle leaves during each of the minLen slots
func departureProfile(minLen int, firstSlotDuration time.Duration) []float32 {
	res := make([]float32, minLen)
	survive := 1.0
	for i := range res {
		duration := tariff.SlotDuration
		if i == 0 {
			duration = firstSlotDuration
		}
		stay := math.Pow(0.5, float64(duration)/float64(departureHalfLife))
		res[i] = float32(survive * (1 - stay))
		survive *= stay
	}

	return res
}
