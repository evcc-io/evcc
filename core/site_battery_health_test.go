package core

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newHealthBattery creates a 10 kWh battery with 20..90% soc limits, soh is optional
func newHealthBattery(name string, soc func() (float64, error), soh func() (float64, error)) config.Device[api.Meter] {
	m := &struct {
		api.Meter
		implement.Caps
	}{&mockMeter{}, implement.New()}

	implement.Has(m, implement.Battery(soc))
	implement.Has(m, implement.BatteryCapacity(func() (float64, error) { return 10, nil }))
	implement.Has(m, implement.BatterySocLimiter(func() (float64, float64, error) { return 20, 90, nil }))
	implement.May(m, implement.BatteryHealth(soh))

	return config.NewStaticDevice[api.Meter](config.Named{Name: name}, m)
}

func static(v float64) func() (float64, error) {
	return func() (float64, error) { return v, nil }
}

func TestBatteryHealthCapacity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		soh      func() (float64, error)
		reported *float64
		capacity float64
	}{
		{"not implemented", nil, nil, 10},
		{"valid", static(80), new(80.0), 8},
		{"above nominal", static(105), new(105.0), 10.5},
		{"zero", static(0), nil, 10},
		{"negative", static(-1), nil, 10},
		{"nan", static(math.NaN()), nil, 10},
		{"inf", static(math.Inf(1)), nil, 10},
		{"not available", func() (float64, error) { return 0, api.ErrNotAvailable }, nil, 10},
		{"never read", func() (float64, error) { return 0, errors.New("read failed") }, nil, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			site := &Site{
				log:           util.NewLogger("foo"),
				batteryMeters: []config.Device[api.Meter]{newHealthBattery("bat", static(50), tc.soh)},
			}
			site.updateBatteryMeters()

			require.Len(t, site.battery.Devices, 1)
			assert.Equal(t, tc.reported, site.battery.Devices[0].Soh)
			assert.Equal(t, tc.capacity, *site.battery.Devices[0].Capacity)
			assert.Equal(t, tc.capacity, site.battery.Capacity)
		})
	}
}

func TestBatteryHealthRetainOnReadError(t *testing.T) {
	var socErr, sohErr error
	dev := newHealthBattery("bat",
		func() (float64, error) { return 50, socErr },
		func() (float64, error) { return 80, sohErr },
	)
	site := &Site{log: util.NewLogger("foo"), batteryMeters: []config.Device[api.Meter]{dev}}

	check := func() {
		t.Helper()
		site.updateBatteryMeters()
		b := site.battery.Devices[0]
		if assert.NotNil(t, b.Soh) && assert.NotNil(t, b.Capacity) {
			assert.Equal(t, 80.0, *b.Soh)
			assert.Equal(t, 8.0, *b.Capacity)
		}
	}

	check()

	sohErr = errors.New("read failed")
	check()
	check()

	sohErr, socErr = nil, errors.New("read failed")
	check()
}

func TestBatteryHealthWeighting(t *testing.T) {
	site := &Site{
		log: util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{
			newHealthBattery("aged", static(100), static(50)),
			newHealthBattery("unknown", static(40), nil),
		},
	}
	site.updateBatteryMeters()

	assert.Equal(t, 15.0, site.battery.Capacity)
	assert.Equal(t, 60.0, site.battery.Soc) // (100*5 + 40*10) / 15
}

func TestBatteryHealthOptimizerRequest(t *testing.T) {
	dev := newHealthBattery("bat", static(50), static(80))
	site := &Site{log: util.NewLogger("foo"), batteryMeters: []config.Device[api.Meter]{dev}}
	site.updateBatteryMeters()

	req, detail := site.batteryRequest(dev, site.battery.Devices[0], nil, 8, 15*time.Minute)

	assert.Equal(t, float32(8000), req.SCapacity)
	assert.Equal(t, float32(4000), req.SInitial)
	assert.Equal(t, float32(1600), req.SMin)
	assert.Equal(t, float32(7200), req.SMax)
	assert.Equal(t, 8.0, detail.Capacity)
}
