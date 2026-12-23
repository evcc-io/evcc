package vehicle

import (
	"encoding/json"
	"testing"

	"github.com/evcc-io/evcc/api"
	stellantis "github.com/fwelvering/stellantis-ssdp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const stellantisTelemetry = `{
  "updatedAt": "2026-11-26T21:16:59.828Z",
  "vehicle": {
    "location": {"geometry": {"type": "Point", "coordinates": [5.1214, 52.0907]}},
    "preconditioning": {"airConditioning": {"status": "Enabled"}},
    "energies": [
      {
        "type": "Electric",
        "level": 49.0,
        "autonomy": 22,
        "extension": {"electric": {"charging": {"plugged": true, "status": "InProgress"}}}
      },
      {"type": "Fuel", "level": 48.0, "autonomy": 432}
    ],
    "odometer": {"mileage": 997.2}
  }
}`

func stellantisTestProvider(t *testing.T, body string) *stellantisProvider {
	t.Helper()

	var res stellantis.Telemetry
	require.NoError(t, json.Unmarshal([]byte(body), &res))

	return &stellantisProvider{statusG: func() (stellantis.Telemetry, error) { return res, nil }}
}

func TestStellantisProvider(t *testing.T) {
	v := stellantisTestProvider(t, stellantisTelemetry)

	soc, err := v.Soc()
	require.NoError(t, err)
	assert.Equal(t, 49.0, soc, "electric level, not the fuel level")

	rng, err := v.Range()
	require.NoError(t, err)
	assert.Equal(t, int64(22), rng)

	odo, err := v.Odometer()
	require.NoError(t, err)
	assert.Equal(t, 997.2, odo)

	status, err := v.Status()
	require.NoError(t, err)
	assert.Equal(t, api.StatusC, status)

	climate, err := v.Climater()
	require.NoError(t, err)
	assert.True(t, climate)

	lat, lon, err := v.Position()
	require.NoError(t, err)
	assert.Equal(t, 52.0907, lat)
	assert.Equal(t, 5.1214, lon)
}

func TestStellantisProviderStatus(t *testing.T) {
	for _, tc := range []struct {
		charging string
		want     api.ChargeStatus
	}{
		{`{"plugged": false, "status": "Disconnected"}`, api.StatusA},
		{`{"plugged": true, "status": "Stopped"}`, api.StatusB},
		{`{"plugged": true, "status": "Finished"}`, api.StatusB},
		{`{"plugged": true, "status": "InProgress"}`, api.StatusC},
	} {
		v := stellantisTestProvider(t, `{"vehicle": {"energies": [{"type": "Electric", "extension": {"electric": {"charging": `+tc.charging+`}}}]}}`)

		status, err := v.Status()
		require.NoError(t, err)
		assert.Equal(t, tc.want, status, tc.charging)
	}
}

func TestStellantisProviderWithoutBattery(t *testing.T) {
	v := stellantisTestProvider(t, `{"vehicle": {"energies": [{"type": "Fuel", "level": 48}]}}`)

	_, err := v.Soc()
	assert.ErrorIs(t, err, api.ErrNotAvailable)

	_, _, err = v.Position()
	assert.ErrorIs(t, err, api.ErrNotAvailable)
}
