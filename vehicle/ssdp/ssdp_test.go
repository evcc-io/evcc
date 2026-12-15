package ssdp

import (
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const telemetry = `{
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

func provider(t *testing.T, body string) *Provider {
	t.Helper()

	var res Telemetry
	require.NoError(t, json.Unmarshal([]byte(body), &res))

	return &Provider{statusG: func() (Telemetry, error) { return res, nil }}
}

func TestProvider(t *testing.T) {
	v := provider(t, telemetry)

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

func TestProviderStatus(t *testing.T) {
	for _, tc := range []struct {
		charging string
		want     api.ChargeStatus
	}{
		{`{"plugged": false, "status": "Disconnected"}`, api.StatusA},
		{`{"plugged": true, "status": "Stopped"}`, api.StatusB},
		{`{"plugged": true, "status": "Finished"}`, api.StatusB},
		{`{"plugged": true, "status": "InProgress"}`, api.StatusC},
	} {
		v := provider(t, `{"vehicle": {"energies": [{"type": "Electric", "extension": {"electric": {"charging": `+tc.charging+`}}}]}}`)

		status, err := v.Status()
		require.NoError(t, err)
		assert.Equal(t, tc.want, status, tc.charging)
	}
}

func TestProviderWithoutBattery(t *testing.T) {
	v := provider(t, `{"vehicle": {"energies": [{"type": "Fuel", "level": 48}]}}`)

	_, err := v.Soc()
	assert.ErrorIs(t, err, api.ErrNotAvailable)

	_, _, err = v.Position()
	assert.ErrorIs(t, err, api.ErrNotAvailable)
}

func TestTokenUserID(t *testing.T) {
	jwt := func(claims string) string {
		return "x." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".y"
	}

	uid, err := Token{ID: jwt(`{"sub": "account-1"}`)}.UserID()
	require.NoError(t, err)
	assert.Equal(t, "account-1", uid)

	for _, id := range []string{"", "x", jwt(`{}`), jwt(`not json`)} {
		_, err := Token{ID: id}.UserID()
		assert.Error(t, err, id)
	}
}

func TestTokenResponse(t *testing.T) {
	previous := Token{Refresh: "refresh", ID: "id"}

	token, err := tokenResponse{AccessToken: "access", ExpiresIn: 3599}.token(previous)
	require.NoError(t, err)
	assert.Equal(t, "refresh", token.Refresh, "kept if the response has none")
	assert.Equal(t, "id", token.ID)
	assert.True(t, token.Valid())
	assert.WithinDuration(t, time.Now().Add(3599*time.Second), token.Expiry, time.Minute)

	_, err = tokenResponse{}.token(previous)
	assert.Error(t, err)

	assert.False(t, Token{Access: "access", Expiry: time.Now().Add(time.Minute)}.Valid(), "renewed shortly before it expires")
}

func TestBrands(t *testing.T) {
	b, err := LookupBrand("Jeep")
	require.NoError(t, err)
	assert.Equal(t, "sp4je://oauth2redirect/", b.redirectURI())
	assert.Equal(t, "https://jeep.identity.stellantis.com/", b.loginPage())

	_, err = LookupBrand("tesla")
	assert.Error(t, err)
}
