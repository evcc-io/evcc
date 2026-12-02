package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlanStrategyJSON(t *testing.T) {
	for _, tc := range []struct {
		name     string
		data     string
		encoded  string
		strategy PlanStrategy
	}{
		{"legacy", `{"continuous":true,"precondition":1800}`, `{"co2":false,"continuous":true,"precondition":1800}`, PlanStrategy{Continuous: true, Precondition: 30 * time.Minute}},
		{"co2", `{"co2":true,"continuous":false,"precondition":900}`, `{"co2":true,"continuous":false,"precondition":900}`, PlanStrategy{Co2: true, Precondition: 15 * time.Minute}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var strategy PlanStrategy
			require.NoError(t, json.Unmarshal([]byte(tc.data), &strategy))
			assert.Equal(t, tc.strategy, strategy)
			data, err := json.Marshal(strategy)
			require.NoError(t, err)
			assert.JSONEq(t, tc.encoded, string(data))
		})
	}
}
