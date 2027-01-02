package vehicle

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/vehicle/niu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// index_info response from https://github.com/evcc-io/evcc/issues/37655, overallTally response is constructed
func TestNiuV5(t *testing.T) {
	v := &Niu{
		Helper: request.NewHelper(util.NewLogger("foo")),
		serial: "SN1",
		token:  niu.Token{AccessToken: "token", Expiry: time.Now().Add(time.Hour)},
	}
	v.apiG = v.batteryAPI

	v.Client.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, niu.UserAgent, req.Header.Get("User-Agent"))
		assert.Equal(t, "token", req.Header.Get("token"))

		var body string
		switch req.Method + " " + req.URL.Path {
		case "GET /v5/scooter/motor_data/index_info":
			assert.Equal(t, "SN1", req.URL.Query().Get("sn"))
			body = `{"data":{"isCharging":0,"isConnected":true,"time":1798624570807,"batteries":{
				"compartmentA":{"isConnected":true,"batteryCharging":95,"gradeBattery":"95.6"},
				"compartmentB":{"isConnected":true,"batteryCharging":95,"gradeBattery":"95.2"}},
				"leftTime":"0","estimatedMileage":105},"desc":"Correcto","status":0}`
		case "POST /v5/motor/overallTally":
			var data map[string]string
			require.NoError(t, json.NewDecoder(req.Body).Decode(&data))
			assert.Equal(t, map[string]string{"sn": "SN1"}, data)
			body = `{"data":{"bindDaysCount":1638,"totalMileage":625.5},"status":0}`
		default:
			t.Errorf("unexpected request: %s %s", req.Method, req.URL)
		}

		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})

	soc, err := v.Soc()
	require.NoError(t, err)
	assert.Equal(t, 95.0, soc)

	rng, err := v.Range()
	require.NoError(t, err)
	assert.Equal(t, int64(105), rng)

	status, err := v.Status()
	require.NoError(t, err)
	assert.Equal(t, api.StatusB, status)

	odo, err := v.Odometer()
	require.NoError(t, err)
	assert.Equal(t, 625.5, odo)
}
