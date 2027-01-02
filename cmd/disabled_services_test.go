package cmd

import (
	"testing"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/stretchr/testify/assert"
)

func TestDisabledServices(t *testing.T) {
	ocpp, semp, eebus := disableOcpp, disableSemp, disableEEBus
	t.Cleanup(func() { disableOcpp, disableSemp, disableEEBus = ocpp, semp, eebus })

	disableOcpp, disableSemp, disableEEBus = false, false, false
	assert.Equal(t, []string{}, disabledServices()) // must not be null in the api

	disableOcpp, disableSemp, disableEEBus = true, true, true
	assert.Equal(t, []string{keys.Ocpp, keys.Shm, keys.EEBus}, disabledServices())
}
