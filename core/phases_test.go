package core

import (
	"testing"

	evbus "github.com/asaskevich/EventBus"
	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// singlePhaseMeter measures a single phase only
type singlePhaseMeter struct {
	power, current, voltage float64
}

func (m *singlePhaseMeter) CurrentPower() (float64, error) { return m.power, nil }
func (m *singlePhaseMeter) Current() (float64, error)      { return m.current, nil }
func (m *singlePhaseMeter) Voltage() (float64, error)      { return m.voltage, nil }

// legacyPhaseMeter reports the same readings as phase L1
type legacyPhaseMeter struct {
	power, current, voltage float64
}

func (m *legacyPhaseMeter) CurrentPower() (float64, error) { return m.power, nil }
func (m *legacyPhaseMeter) Currents() (float64, float64, float64, error) {
	return m.current, 0, 0, nil
}

func (m *legacyPhaseMeter) Voltages() (float64, float64, float64, error) {
	return m.voltage, 0, 0, nil
}

func (m *legacyPhaseMeter) Powers() (float64, float64, float64, error) {
	return m.power, 0, 0, nil
}

func TestLoadpointSinglePhaseMeter(t *testing.T) {
	for name, meter := range map[string]api.Meter{
		"single phase":  &singlePhaseMeter{2300, 10, 230},
		"phase L1 only": &legacyPhaseMeter{2300, 10, 230},
	} {
		t.Run(name, func(t *testing.T) {
			lp := &Loadpoint{
				log:         util.NewLogger("foo"),
				bus:         evbus.New(),
				clock:       clock.NewMock(),
				chargeMeter: newChargeMeter(meter),
				status:      api.StatusC,
				phases:      3,
			}

			assert.Equal(t, 2300.0, lp.UpdateChargePowerAndCurrents())
			assert.Equal(t, []float64{10, 0, 0}, lp.chargeCurrents)

			lp.phasesFromChargeCurrents()
			assert.Equal(t, 1, lp.GetMeasuredPhases())

			lp.updateChargeVoltages()
			assert.Equal(t, 1, lp.GetPhases())
		})
	}
}

func TestGridSinglePhaseMeter(t *testing.T) {
	for name, meter := range map[string]api.Meter{
		"single phase":  &singlePhaseMeter{-2300, 10, 230},
		"phase L1 only": &legacyPhaseMeter{-2300, 10, 230},
	} {
		t.Run(name, func(t *testing.T) {
			ch := make(chan util.Param, 16)
			site := &Site{
				log:       util.NewLogger("foo"),
				valueChan: ch,
				gridMeter: config.NewStaticDevice(config.Named{Name: "grid"}, meter),
			}

			require.NoError(t, site.updateGridMeter())

			var found bool
			for len(ch) > 0 {
				if p := <-ch; p.Key == "grid" {
					found = true
					mm := p.Val.(types.Measurement)
					assert.Equal(t, []float64{-10, 0, 0}, mm.Currents)
					assert.Equal(t, []float64{230, 0, 0}, mm.Voltages)
					assert.Equal(t, []float64{-2300, 0, 0}, mm.Powers)
				}
			}
			assert.True(t, found)
		})
	}
}
