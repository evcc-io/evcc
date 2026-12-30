package core

import (
	"strconv"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/circuit"
	"github.com/evcc-io/evcc/core/coordinator"
	"github.com/evcc-io/evcc/core/metrics"
	"github.com/evcc-io/evcc/core/prioritizer"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// waitingCharger has a vehicle connected that did not follow the offer yet
type waitingCharger struct {
	*drawingCharger
	id string
}

func (c *waitingCharger) Status() (api.ChargeStatus, error) { return api.StatusB, nil }

func (c *waitingCharger) Identify() ([]string, error) { return []string{c.id}, nil }

func (c *waitingCharger) CurrentPower() (float64, error) { return 0, nil }

func (c *waitingCharger) Currents() (float64, float64, float64, error) { return 0, 0, 0, nil }

// fastVehicle switches the loadpoint to now mode when identified
type fastVehicle struct {
	api.Vehicle
	id string
}

func (v *fastVehicle) Capacity() float64 { return 0 }

func (v *fastVehicle) Features() []api.Feature { return nil }

func (v *fastVehicle) Phases() int { return 0 }

func (v *fastVehicle) GetTitle() string { return v.id }

func (v *fastVehicle) Icon() string { return "" }

func (v *fastVehicle) Soc() (float64, error) { return 0, api.ErrNotAvailable }

func (v *fastVehicle) Identifiers() []string { return []string{v.id} }

func (v *fastVehicle) OnIdentified() api.ActionConfig {
	return api.ActionConfig{Mode: api.ModeNow}
}

func TestStartupSharesCircuit(t *testing.T) {
	for _, tc := range []struct {
		name       string
		mode       api.ChargeMode
		identified bool // vehicle is identified on the first update
		requested  bool // update is requested before the first update, e.g. by restored settings
	}{
		{"fast charging", api.ModeNow, false, false},
		{"vehicle identified", api.ModeSmart, true, false},
		{"update requested", api.ModeNow, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testStartupSharesCircuit(t, tc.mode, tc.identified, tc.requested)
		})
	}
}

func testStartupSharesCircuit(t *testing.T, mode api.ChargeMode, identified, requested bool) {
	t.Helper()

	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, metrics.SetupSchema())

	home, err := metrics.NewCollector(metrics.Home, metrics.Home, "")
	require.NoError(t, err)

	const limit = 63.0

	c, err := circuit.New(util.NewLogger("circuit"), "main", limit, 0, nil, time.Minute)
	require.NoError(t, err)

	site := NewSite()
	site.circuit = c
	site.collectors[metrics.Home] = home
	site.tariffs = new(tariff.Tariffs)
	site.stats = &Stats{updated: time.Now()}
	site.prioritizer = prioritizer.New(nil)

	const count = 10

	var vehicles []api.Vehicle
	if identified {
		for i := range count {
			vehicles = append(vehicles, &fastVehicle{id: strconv.Itoa(i)})
		}
	}
	coord := coordinator.New(util.NewLogger("coordinator"), vehicles)
	site.lpUpdateChan = make(chan *Loadpoint, count)

	for i := range count {
		charger := &waitingCharger{new(drawingCharger), strconv.Itoa(i)}

		lp := meterlessLoadpoint(charger, c, api.StatusNone, 0)
		lp.chargeMeter = newChargeMeter(charger)
		lp.chargeRater, lp.chargeTimer = &Null{}, &Null{}
		lp.phases, lp.phasesConfigured = 3, 3
		lp.mode = mode
		lp.coordinator = coordinator.NewAdapter(lp, coord)
		attachListeners(t, lp)
		lp.lpChan = site.lpUpdateChan
		site.loadpoints = append(site.loadpoints, lp)
	}

	if requested {
		for _, lp := range site.loadpoints {
			lp.RequestUpdate()
		}
	}

	site.update(site.loadpoints[0])
	assert.True(t, site.updateAfterStartup(nil))
	assert.Empty(t, site.lpUpdateChan)

	var offered float64
	for _, lp := range site.loadpoints {
		assert.Equal(t, api.StatusB, lp.GetStatus())
		assert.Equal(t, api.ModeNow, lp.GetMode())
		offered += lp.offeredCurrent
	}
	assert.Positive(t, offered)
	assert.LessOrEqual(t, offered, limit)
}

func TestStartupKeepsRequestWithoutCircuit(t *testing.T) {
	c, err := circuit.New(util.NewLogger("circuit"), "main", 63, 0, nil, time.Minute)
	require.NoError(t, err)

	site := NewSite()
	site.tariffs = new(tariff.Tariffs)
	site.lpUpdateChan = make(chan *Loadpoint, 2)

	for _, circuit := range []api.Circuit{c, nil} {
		lp := meterlessLoadpoint(new(drawingCharger), circuit, api.StatusNone, 0)
		lp.lpChan = site.lpUpdateChan
		lp.RequestUpdate()
	}

	assert.True(t, site.updateAfterStartup(nil))
	require.Len(t, site.lpUpdateChan, 1)
	assert.Nil(t, (<-site.lpUpdateChan).GetCircuit())
}

func TestStartupStopped(t *testing.T) {
	site := NewSite()
	site.tariffs = new(tariff.Tariffs)
	site.loadpoints = []*Loadpoint{meterlessLoadpoint(new(drawingCharger), nil, api.StatusNone, 0)}

	stopC := make(chan struct{})
	close(stopC)
	assert.False(t, site.updateAfterStartup(stopC))
}
