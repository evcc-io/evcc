package core

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	optimizer "github.com/evcc-io/optimizer/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEosSeries(t *testing.T) {
	// 5 of 15 minutes left in the first slot, 2 slots since midnight
	assert.Equal(t, []float64{300, 300, 300, 200}, eosSeries([]float32{100, 200}, 2, 1.0/3))
}

// TestOptimizerCompare verifies that the EOS plan is applied and the evcc plan published for comparison
func TestOptimizerCompare(t *testing.T) {
	start := time.Now().Truncate(tariff.SlotDuration)
	dt := []int{900, 900, 900, 900}

	req := optimizer.OptimizationInput{
		TimeSeries: optimizer.TimeSeries{
			Dt: dt,
			Gt: make([]float32, len(dt)),
			Ft: make([]float32, len(dt)),
			PN: make([]float32, len(dt)),
			PE: make([]float32, len(dt)),
		},
		Batteries: []optimizer.BatteryConfig{{CMax: 5000, DMax: 5000, SCapacity: 10e3, SInitial: 5e3, SMax: 10e3}},
	}
	details := requestDetails{
		Timestamps:     asTimestamps(dt, start),
		BatteryDetails: []batteryDetail{{Type: batteryTypeBattery, Name: "home"}},
	}

	for _, tc := range []struct {
		name              string
		eos               bool // EOS_URI set
		evccOk, eosOk     bool
		applied, compared string // import of the first slot by published key, empty = not published
		backend           string
	}{
		{name: "evcc only", evccOk: true, applied: "100"},
		{name: "evcc only failed"},
		{name: "both", eos: true, evccOk: true, eosOk: true, applied: "200", compared: "100", backend: "eos"},
		{name: "evcc failed", eos: true, eosOk: true, applied: "200", backend: "eos"},
		{name: "eos failed", eos: true, evccOk: true, compared: "100"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evcc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if !tc.evccOk {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(optimizer.OptimizationResult{
					Status:     optimizer.Optimal,
					GridImport: []float32{100, 0, 0, 0},
					Batteries:  make([]optimizer.BatteryResult, 1),
				})
			}))
			defer evcc.Close()
			t.Setenv("OPTIMIZER_URI", evcc.URL)

			eos := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if !tc.eosOk {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				fmt.Fprintf(w, `{"solution":{"data":{%q:{"grid_consumption_energy_wh":200}}}}`, start.Format(time.RFC3339))
			}))
			defer eos.Close()
			t.Setenv("EOS_URI", "")
			if tc.eos {
				t.Setenv("EOS_URI", eos.URL)
			}
			clear(eosConfig)

			valueChan := make(chan util.Param, 32)
			site := &Site{log: util.NewLogger("foo"), valueChan: valueChan}

			err := site.optimizerSolveRequest(req, details, 0)
			assert.Equal(t, tc.applied != "", err == nil, err)
			close(valueChan)

			published := make(map[string]optimizerResult)
			for p := range valueChan {
				if res, ok := p.Val.(optimizerResult); ok {
					published[p.Key] = res
				}
			}

			for key, want := range map[string]string{"evopt": tc.applied, "evopt-compare": tc.compared} {
				res, ok := published[key]
				require.Equal(t, want != "", ok, key)
				if ok {
					assert.Equal(t, want, fmt.Sprint(res.Res.GridImport[0]), key)
				}
			}

			assert.Equal(t, tc.backend, published["evopt"].Backend)
			if tc.compared != "" {
				assert.Equal(t, "evcc", published["evopt-compare"].Backend)
			}
		})
	}
}

// TestEosOptimize plans against a running EOS, e.g. EOS_URI=http://127.0.0.1:8503
func TestEosOptimize(t *testing.T) {
	uri := eosURI()
	if uri == "" {
		t.Skip("EOS_URI not set")
	}

	const slots = 97
	now := time.Now()

	dt := make([]int, slots)
	for i := range dt {
		dt[i] = 900
	}
	dt[0] = int(now.Truncate(15*time.Minute).Add(15*time.Minute).Sub(now) / time.Second)
	ts := asTimestamps(dt, now)

	series := func(f func(h int) float32) []float32 {
		res := make([]float32, slots)
		for i := range res {
			res[i] = f(ts[i].Local().Hour())
		}
		res[0] *= float32(dt[0]) / 900
		return res
	}

	// vehicle goal of 48 kWh after 12 hours
	const goalSlot = 48
	goal := make([]float32, slots)
	goal[goalSlot] = 48e3

	req := optimizer.OptimizationInput{
		TimeSeries: optimizer.TimeSeries{
			Dt: dt,
			Gt: series(func(int) float32 { return 125 }),
			Ft: series(func(h int) float32 {
				if h >= 10 && h < 15 {
					return 1000
				}
				return 0
			}),
			PN: series(func(h int) float32 {
				if h < 6 {
					return 0.10e-3
				}
				return 0.30e-3
			}),
			PE: series(func(int) float32 { return 0.08e-3 }),
		},
		Batteries: []optimizer.BatteryConfig{
			{CMin: 4140, CMax: 11040, SInitial: 18e3, SMax: 60e3, SGoal: goal, ChargeFromGrid: true},
			{CMax: 5000, DMax: 5000, SCapacity: 10e3, SMin: 1e3, SInitial: 4e3, SMax: 9.5e3, ChargeFromGrid: true},
		},
	}
	req.TimeSeries.PN[0] *= 900 / float32(dt[0]) // prices are not prorated
	req.TimeSeries.PE[0] *= 900 / float32(dt[0])

	lp := 0
	details := requestDetails{
		Timestamps: ts,
		BatteryDetails: []batteryDetail{
			{Type: batteryTypeVehicle, Capacity: 60, loadpoint: &lp},
			{Type: batteryTypeBattery, Name: "Home Battery"},
		},
	}

	client := request.NewHelper(util.NewLogger("eos"))
	client.Timeout = 5 * time.Minute

	res, err := eosOptimize(client, uri, req, details)
	require.NoError(t, err)
	require.Len(t, res.Batteries, 2)
	require.Len(t, res.GridImport, slots)

	vehicle, battery := res.Batteries[0], res.Batteries[1]
	for i := range slots {
		assert.GreaterOrEqual(t, battery.StateOfCharge[i], float32(1e3-1), "battery min soc, slot %d", i)
		assert.LessOrEqual(t, battery.StateOfCharge[i], float32(9.5e3+1), "battery max soc, slot %d", i)
		assert.LessOrEqual(t, vehicle.ChargingPower[i], float32(11040.0/4+1), "vehicle max power, slot %d", i)
		assert.False(t, math.IsNaN(float64(vehicle.StateOfCharge[i])))
	}

	assert.GreaterOrEqual(t, vehicle.StateOfCharge[goalSlot], float32(47e3), "vehicle goal at deadline")

	var charged float32
	for _, e := range vehicle.ChargingPower {
		charged += e
	}
	assert.Greater(t, charged, float32(25e3), "vehicle charged")

	if os.Getenv("EOS_DEBUG") != "" {
		for i := range slots {
			t.Logf("%s grid %5.0f/%5.0f  vehicle +%5.0f soc %6.0f  battery +%4.0f -%4.0f soc %5.0f", ts[i].Local().Format("15:04"),
				res.GridImport[i], res.GridExport[i], vehicle.ChargingPower[i], vehicle.StateOfCharge[i],
				battery.ChargingPower[i], battery.DischargingPower[i], battery.StateOfCharge[i])
		}
	}
}

// TestEosReplay plans the request of a running evcc with EOS and compares both plans, e.g.
// curl 'http://evcc:7070/api/state?jq=.evopt' -o evopt.json; EOS_REPLAY=evopt.json EOS_URI=http://127.0.0.1:8503
func TestEosReplay(t *testing.T) {
	uri, file := eosURI(), os.Getenv("EOS_REPLAY")
	if uri == "" || file == "" {
		t.Skip("EOS_URI or EOS_REPLAY not set")
	}

	b, err := os.ReadFile(file)
	require.NoError(t, err)

	var snap optimizerResult
	require.NoError(t, json.Unmarshal(b, &snap))
	req, details, evcc := snap.Req, snap.Details, snap.Res
	dt := req.TimeSeries.Dt

	// the details do not carry the loadpoint
	for i, d := range details.BatteryDetails {
		if d.Type != batteryTypeBattery {
			details.BatteryDetails[i].loadpoint = &i
		}
	}

	// EOS plans from the running slot on: move the request by whole slots
	shift := time.Now().Truncate(15 * time.Minute).Sub(details.Timestamps[0].Truncate(15 * time.Minute))
	for i := range details.Timestamps {
		details.Timestamps[i] = details.Timestamps[i].Add(shift)
	}

	client := request.NewHelper(util.NewLogger("eos"))
	client.Timeout = 5 * time.Minute

	eos, err := eosOptimize(client, uri, req, details)
	require.NoError(t, err)

	// compare the quarter hour slots that EOS plans
	n := 1
	for n < len(dt) && dt[n] == 900 {
		n++
	}
	n = n / 4 * 4

	summary := func(name string, res optimizer.OptimizationResult) {
		var cost, imp, exp float64
		for i := range n {
			imp += float64(res.GridImport[i])
			exp += float64(res.GridExport[i])
			cost += float64(res.GridImport[i]*req.TimeSeries.PN[i] - res.GridExport[i]*req.TimeSeries.PE[i])
		}
		t.Logf("%-5s %d slots: import %6.0f Wh, export %6.0f Wh, cost %6.3f", name, n, imp, exp, cost)

		for i, bat := range res.Batteries {
			var charge, discharge float64
			for j := range n {
				charge += float64(bat.ChargingPower[j])
				discharge += float64(bat.DischargingPower[j])
			}
			end := float64(bat.StateOfCharge[n-1])
			cost -= end * float64(req.Batteries[i].PA)
			t.Logf("      %-20s charge %6.0f Wh, discharge %6.0f Wh, soc %6.0f -> %6.0f Wh", details.BatteryDetails[i].Title, charge, discharge, req.Batteries[i].SInitial, end)
		}
		t.Logf("      cost less value of stored energy %6.3f", cost)
	}

	summary("evcc", evcc)
	summary("eos", eos)

	if os.Getenv("EOS_DEBUG") != "" {
		for i := range n {
			line := fmt.Sprintf("%s pv %4.0f load %4.0f price %.3f |", details.Timestamps[i].Local().Format("02 15:04"), req.TimeSeries.Ft[i], req.TimeSeries.Gt[i], req.TimeSeries.PN[i]*1e3)
			for _, res := range []optimizer.OptimizationResult{evcc, eos} {
				line += fmt.Sprintf(" grid %5.0f/%4.0f", res.GridImport[i], res.GridExport[i])
				for _, bat := range res.Batteries {
					line += fmt.Sprintf(" %+5.0f (%5.0f)", bat.ChargingPower[i]-bat.DischargingPower[i], bat.StateOfCharge[i])
				}
				line += " |"
			}
			t.Log(line)
		}
	}
}
