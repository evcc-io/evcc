package core

import (
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
)

type mockBatteryPowerLimiter struct {
	api.Meter
	charge, discharge float64
	err               error
}

func (m *mockBatteryPowerLimiter) GetPowerLimits() (float64, float64, error) {
	return m.charge, m.discharge, m.err
}

func (m *mockBatteryPowerLimiter) Soc() (float64, error) {
	return 50, nil
}

type mockMeter struct {
	api.Meter
}

func (m *mockMeter) CurrentPower() (float64, error) {
	return 0, nil
}

func (m *mockMeter) Soc() (float64, error) {
	return 50, nil
}

func TestBatteryMaxDischargePowerAggregation(t *testing.T) {
	site := &Site{
		log: util.NewLogger("foo"),
	}

	// one battery with limit, one without
	m1 := &mockBatteryPowerLimiter{Meter: &mockMeter{}, discharge: 2000}
	m2 := &mockMeter{}

	site.batteryMeters = []config.Device[api.Meter]{
		config.NewStaticDevice[api.Meter](config.Named{Name: "bat1"}, m1),
		config.NewStaticDevice[api.Meter](config.Named{Name: "bat2"}, m2),
	}

	site.updateBatteryMeters()
	assert.Nil(t, site.GetBatteryMaxDischargePower())

	// one battery with charge limit only
	m4 := &mockBatteryPowerLimiter{Meter: &mockMeter{}, charge: 2000}
	site.batteryMeters = []config.Device[api.Meter]{
		config.NewStaticDevice[api.Meter](config.Named{Name: "bat1"}, m1),
		config.NewStaticDevice[api.Meter](config.Named{Name: "bat4"}, m4),
	}

	site.updateBatteryMeters()
	assert.Nil(t, site.GetBatteryMaxDischargePower())

	// both batteries with limit
	m3 := &mockBatteryPowerLimiter{Meter: &mockMeter{}, discharge: 3000}
	site.batteryMeters = []config.Device[api.Meter]{
		config.NewStaticDevice[api.Meter](config.Named{Name: "bat1"}, m1),
		config.NewStaticDevice[api.Meter](config.Named{Name: "bat3"}, m3),
	}

	site.updateBatteryMeters()
	if res := site.GetBatteryMaxDischargePower(); assert.NotNil(t, res) {
		assert.Equal(t, 5000.0, *res)
	}
}

type mockBatterySocLimiter struct {
	api.Meter
	soc, min, max float64
}

func (m *mockBatterySocLimiter) Soc() (float64, error) {
	return m.soc, nil
}

func (m *mockBatterySocLimiter) GetSocLimits() (float64, float64, error) {
	return m.min, m.max, nil
}

type mockLimiter struct {
	mockBatterySocLimiter
	discharge float64
}

func (m *mockLimiter) GetPowerLimits() (float64, float64, error) {
	return 0, m.discharge, nil
}

func TestBatteryMaxDischargePowerWithMinSoc(t *testing.T) {
	site := &Site{
		log: util.NewLogger("foo"),
	}

	// one battery empty (soc <= min), one normal
	m1 := &mockLimiter{mockBatterySocLimiter: mockBatterySocLimiter{Meter: &mockMeter{}, soc: 10, min: 20}, discharge: 2000}
	m2 := &mockLimiter{mockBatterySocLimiter: mockBatterySocLimiter{Meter: &mockMeter{}, soc: 50, min: 20}, discharge: 3000}

	site.batteryMeters = []config.Device[api.Meter]{
		config.NewStaticDevice[api.Meter](config.Named{Name: "bat1"}, m1),
		config.NewStaticDevice[api.Meter](config.Named{Name: "bat2"}, m2),
	}

	site.updateBatteryMeters()
	if assert.Len(t, site.battery.Devices, 2) {
		assert.Equal(t, 20.0, *site.battery.Devices[0].MinSoc, "soc limits kept on the measurement")
	}
	// Only m2 should contribute
	if res := site.GetBatteryMaxDischargePower(); assert.NotNil(t, res) {
		assert.Equal(t, 3000.0, *res)
	}

	// Both empty
	m3 := &mockLimiter{mockBatterySocLimiter: mockBatterySocLimiter{Meter: &mockMeter{}, soc: 15, min: 20}, discharge: 3000}
	site.batteryMeters = []config.Device[api.Meter]{
		config.NewStaticDevice[api.Meter](config.Named{Name: "bat1"}, m1),
		config.NewStaticDevice[api.Meter](config.Named{Name: "bat3"}, m3),
	}

	site.updateBatteryMeters()
	if res := site.GetBatteryMaxDischargePower(); assert.NotNil(t, res) {
		assert.Equal(t, 0.0, *res)
	}
}

func TestBatteryMaxDischargePowerWithoutSocLimits(t *testing.T) {
	for _, tc := range []struct {
		soc, expected float64
	}{
		{0, 0},
		{1, 2000},
	} {
		// battery without api.BatterySocLimiter
		m := struct {
			api.Meter
			api.Battery
			api.BatteryPowerLimiter
		}{
			&mockMeter{},
			implement.Battery(func() (float64, error) { return tc.soc, nil }),
			&mockBatteryPowerLimiter{discharge: 2000},
		}

		site := &Site{
			log: util.NewLogger("foo"),
			batteryMeters: []config.Device[api.Meter]{
				config.NewStaticDevice[api.Meter](config.Named{Name: "bat"}, m),
			},
		}

		site.updateBatteryMeters()
		if res := site.GetBatteryMaxDischargePower(); assert.NotNil(t, res) {
			assert.Equal(t, tc.expected, *res, "soc %.0f", tc.soc)
		}
	}
}
