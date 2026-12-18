package server

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/evcc-io/evcc/core"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util/sponsor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorStatus(t *testing.T) {
	// settings the optimizer decides on are rejected as conflict, not bad request
	assert.Equal(t, http.StatusConflict, errorStatus(core.ErrOptimizerAutomatic))
	assert.Equal(t, http.StatusConflict, errorStatus(fmt.Errorf("smart cost limit: %w", core.ErrOptimizerAutomatic)))
	assert.Equal(t, http.StatusBadRequest, errorStatus(errors.New("boom")))
}

func TestOptimizerAutomaticWithoutSponsor(t *testing.T) {
	require.False(t, sponsor.IsAuthorized())

	for _, k := range []string{keys.Experimental, keys.Optimizer} {
		settings.SetBool(k, true)
	}
	settings.SetString(keys.OptimizerAutomatic, core.OptimizerAutomaticFull)
	t.Cleanup(func() {
		for _, k := range []string{keys.Experimental, keys.Optimizer} {
			settings.SetBool(k, false)
		}
		settings.SetString(keys.OptimizerAutomatic, core.OptimizerAutomaticOff)
	})

	site := &core.Site{}

	t.Setenv("OPTIMIZER_URI", "")
	assert.False(t, site.Automatic())

	t.Setenv("OPTIMIZER_URI", core.OPTIMIZER_URI+"/")
	assert.False(t, site.Automatic())

	t.Setenv("OPTIMIZER_URI", "http://localhost:7050")
	assert.True(t, site.Automatic())
}
