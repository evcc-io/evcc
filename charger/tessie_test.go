package charger

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type tessieTransport map[string]int

func (t tessieTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t[req.URL.Path]++

	body := `{"charge_state":{"charging_state":"Charging","charger_power":11,"charge_energy_added":5}}`
	if strings.HasSuffix(req.URL.Path, "/location") {
		body = `{"saved_location":"home"}`
	}

	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

func TestTessieSharesRequests(t *testing.T) {
	c, err := NewTessieFromConfig(t.Context(), map[string]any{"vin": "vin", "token": "token", "location": "home"})
	require.NoError(t, err)

	wb := c.(*Tessie)
	requests := make(tessieTransport)
	wb.client.Transport = requests

	status, err := wb.Status()
	require.NoError(t, err)
	assert.Equal(t, api.StatusC, status)

	enabled, err := wb.Enabled()
	require.NoError(t, err)
	assert.True(t, enabled)

	power, err := wb.CurrentPower()
	require.NoError(t, err)
	assert.Equal(t, 11e3, power)

	energy, err := wb.ChargedEnergy()
	require.NoError(t, err)
	assert.Equal(t, 5.0, energy)

	assert.Equal(t, tessieTransport{"/vin/state": 1, "/vin/location": 1}, requests)

	// state is read again after a command
	require.NoError(t, wb.Enable(true))
	_, err = wb.Enabled()
	require.NoError(t, err)
	assert.Equal(t, 2, requests["/vin/state"])
}
