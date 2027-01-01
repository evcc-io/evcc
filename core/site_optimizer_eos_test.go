package core

import (
	"math"
	"os"
	"testing"
	"time"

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
