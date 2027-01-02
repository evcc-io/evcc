package meter

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newHomeWizardTestServer(t *testing.T, productType string, data string) string {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api":
			fmt.Fprintf(w, `{"product_type":%q,"api_version":"v1"}`, productType)
		case "/api/v1/data":
			fmt.Fprint(w, data)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	return srv.URL
}

func TestHomeWizardP1MeterReportsPeakPower(t *testing.T) {
	url := newHomeWizardTestServer(t, "HWE-P1", `{"active_power_w":1203.000,"montly_power_peak_w":2670.000}`)

	m, err := NewHomeWizard(url, "grid", time.Millisecond)
	require.NoError(t, err)

	peak, ok := api.Cap[api.MeterPeakPower](m)
	require.True(t, ok, "P1 Meter must report MeterPeakPower")

	p, err := peak.PeakPower()
	require.NoError(t, err)
	assert.Equal(t, 2670.0, p)
}

func TestHomeWizardKwhMeterHasNoPeakPower(t *testing.T) {
	url := newHomeWizardTestServer(t, "HWE-KWH1", `{"active_power_w":1203.000}`)

	m, err := NewHomeWizard(url, "grid", time.Millisecond)
	require.NoError(t, err)

	assert.False(t, api.HasCap[api.MeterPeakPower](m), "kWh Meter has no capacity-tariff peak to report")
}
