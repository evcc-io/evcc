package server

import (
	"testing"

	"github.com/evcc-io/evcc/charger/ocpp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateForwarderRules(t *testing.T) {
	billing := ocpp.ForwarderRule{StationID: "s", UpstreamURL: "wss://billing", Mode: ocpp.ForwarderModeAuthorize}
	reporting := ocpp.ForwarderRule{StationID: "s", UpstreamURL: "wss://reporting", Mode: ocpp.ForwarderModeReport}

	assert.NoError(t, validateForwarderRules(nil))
	assert.NoError(t, validateForwarderRules([]ocpp.ForwarderRule{billing, reporting}))
	assert.NoError(t, validateForwarderRules([]ocpp.ForwarderRule{reporting}), "reporting alone is valid")

	other := billing
	other.StationID = "t"
	assert.NoError(t, validateForwarderRules([]ocpp.ForwarderRule{billing, other}), "one per station")

	second := ocpp.ForwarderRule{StationID: "s", UpstreamURL: "wss://other"}
	assert.Error(t, validateForwarderRules([]ocpp.ForwarderRule{billing, second}), "two services above reporting")

	legacy := ocpp.ForwarderRule{StationID: "s", UpstreamURL: "wss://legacy", ReadOnly: true}
	assert.Error(t, validateForwarderRules([]ocpp.ForwarderRule{billing, legacy}), "readOnly without mode is authorize")

	assert.Error(t, validateForwarderRules([]ocpp.ForwarderRule{{StationID: "s", Mode: ocpp.ForwarderModeReport}}), "url required")
	assert.Error(t, validateForwarderRules([]ocpp.ForwarderRule{{StationID: "s", UpstreamURL: "wss://a", Mode: "bogus"}}), "unknown mode")

	copied := reporting
	copied.UpstreamURL = "wss://reporting/"
	assert.Error(t, validateForwarderRules([]ocpp.ForwarderRule{reporting, copied}), "listed twice")

	own := reporting
	own.UpstreamStationID = "s"
	assert.Error(t, validateForwarderRules([]ocpp.ForwarderRule{reporting, own}), "listed twice under its effective id")

	main := billing
	main.UpstreamURL = "wss://reporting"
	assert.Error(t, validateForwarderRules([]ocpp.ForwarderRule{main, reporting}), "same upstream station as the billing service")

	main.UpstreamStationID = "billing"
	assert.NoError(t, validateForwarderRules([]ocpp.ForwarderRule{main, reporting}), "another station at the same server")
}

func TestRestoreMaskedRules(t *testing.T) {
	stored := []ocpp.ForwarderRule{
		{StationID: "s", UpstreamURL: "wss://billing", Password: "billing-secret", CaCert: "pem"},
		{StationID: "s", UpstreamURL: "wss://copy", Password: "secret", Mode: ocpp.ForwarderModeReport},
	}

	submitted := []ocpp.ForwarderRule{
		{StationID: "s", UpstreamURL: "wss://copy", Password: masked, Mode: ocpp.ForwarderModeReport},
		{StationID: "s", UpstreamURL: "wss://billing", Password: masked, CaCert: masked},
	}
	require.NoError(t, restoreMaskedRules(stored, submitted))
	assert.Equal(t, "secret", submitted[0].Password)
	assert.Equal(t, "billing-secret", submitted[1].Password)
	assert.Equal(t, "pem", submitted[1].CaCert)

	submitted = []ocpp.ForwarderRule{{StationID: "s", UpstreamURL: "wss://other", Password: masked}}
	assert.Error(t, restoreMaskedRules(stored, submitted), "a changed upstream has no secrets to restore")

	submitted = []ocpp.ForwarderRule{{StationID: "t", UpstreamURL: "wss://copy", Password: masked}}
	assert.Error(t, restoreMaskedRules(stored, submitted), "another station has no secrets to restore")

	submitted = []ocpp.ForwarderRule{{StationID: "s", UpstreamURL: "wss://other", Password: "typed"}}
	assert.NoError(t, restoreMaskedRules(stored, submitted), "entered secrets need no restoring")
}

func TestRestoreMaskedRulesAfterStationIdEdit(t *testing.T) {
	stored := []ocpp.ForwarderRule{{StationID: "s", UpstreamURL: "wss://copy", UpstreamStationID: "old", Password: "secret", Mode: ocpp.ForwarderModeReport}}

	submitted := []ocpp.ForwarderRule{{StationID: "s", UpstreamURL: "wss://copy/", UpstreamStationID: "new", Password: masked, Mode: ocpp.ForwarderModeReport}}
	require.NoError(t, restoreMaskedRules(stored, submitted))
	assert.Equal(t, "secret", submitted[0].Password)

	stored = append(stored, ocpp.ForwarderRule{StationID: "s", UpstreamURL: "wss://copy", UpstreamStationID: "other", Password: "second", Mode: ocpp.ForwarderModeReport})
	submitted = []ocpp.ForwarderRule{{StationID: "s", UpstreamURL: "wss://copy", UpstreamStationID: "new", Password: masked, Mode: ocpp.ForwarderModeReport}}
	assert.Error(t, restoreMaskedRules(stored, submitted), "ambiguous: two stored services share the URL")
}
