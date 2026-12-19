package vehicle

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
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

func TestStellantisProviderWakeUp(t *testing.T) {
	stale := `{"updatedAt": "2020-01-01T00:00:00Z", "vehicle": {"energies": [{"type": "Electric", "extension": {"electric": {"charging": {"plugged": true, "status": "InProgress"}}}}]}}`

	for _, tc := range []struct {
		name string
		body string
		wake bool
	}{
		{"plugged and stale", stale, true},
		{"finished", strings.Replace(stale, "InProgress", "Finished", 1), false},
		{"not plugged", strings.Replace(stale, `"plugged": true`, `"plugged": false`, 1), false},
		{"fresh", strings.Replace(stale, "2020-01-01T00:00:00Z", time.Now().UTC().Format(time.RFC3339), 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var res stellantis.Telemetry
			require.NoError(t, json.Unmarshal([]byte(tc.body), &res))

			woken := make(chan struct{}, 2)
			v := &stellantisProvider{
				log:      util.NewLogger("test"),
				reset:    func() {},
				expiry:   5 * time.Minute,
				interval: time.Hour,
				wake: func() error {
					woken <- struct{}{}
					return nil
				},
			}

			v.refresh(res)
			v.refresh(res)

			if tc.wake {
				select {
				case <-woken:
				case <-time.After(time.Second):
					t.Fatal("not woken up")
				}
			}

			time.Sleep(50 * time.Millisecond)
			assert.Empty(t, woken, "once per interval")
		})
	}
}
