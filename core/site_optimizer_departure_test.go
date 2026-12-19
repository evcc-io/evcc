package core

import (
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
)

func TestDepartureProfile(t *testing.T) {
	const day = 96

	res := departureProfile(2*day, 5*time.Minute)

	assert.Len(t, res, 2*day)
	assert.InDelta(t, 0.5, lo.Sum(res[:day]), 0.01, "half the mass within 24h")
	assert.InDelta(t, 0.75, lo.Sum(res), 0.01, "three quarters within 48h")
	assert.Less(t, res[0], res[1], "the running first slot carries 5 of 15 minutes")
	for i := 2; i < len(res); i++ {
		assert.Less(t, res[i], res[i-1], "constant hazard decays")
	}
}
