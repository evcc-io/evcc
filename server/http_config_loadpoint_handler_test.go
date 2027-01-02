package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// TestLoadpointConfigDisabledNilInstance ensures loadpointConfig does not panic
// for a disabled loadpoint whose instance was never created (nil loadpoint.API).
func TestLoadpointConfigDisabledNilInstance(t *testing.T) {
	conf := config.Config{
		Class:      templates.Loadpoint,
		Properties: config.Properties{Disable: true},
		Data: map[string]any{
			"charger": "wallbox",
			"meter":   "lp-meter",
			"title":   "Garage",
			"mode":    "pv", // runtime setting persisted by the settings adapter
		},
	}

	var instance loadpoint.API // nil: disabled loadpoint has no live instance
	dev := config.NewConfigurableDevice(&conf, instance, nil)

	var res loadpointFullConfig
	require.NotPanics(t, func() {
		var err error
		res, err = loadpointConfig(dev)
		require.NoError(t, err)
	})

	assert.True(t, res.Disable)
	assert.Equal(t, "wallbox", res.Charger)
	assert.Equal(t, "lp-meter", res.Meter)
}

// a failed loadpoint with undecodable config must not break the loadpoint list
func TestLoadpointsConfigUndecodable(t *testing.T) {
	var instance loadpoint.API // nil: failed loadpoint has no live instance
	dev := config.NewStaticDevice(config.Named{
		Name:  "lp-1",
		Other: map[string]any{"charger": "wallbox", "priority": "abc"},
	}, instance)
	require.NoError(t, config.Loadpoints().Add(dev))
	t.Cleanup(func() { _ = config.Loadpoints().Delete("lp-1") })

	rec := httptest.NewRecorder()
	loadpointsConfigHandler()(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	var res []loadpointFullConfig
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.Len(t, res, 1)
	assert.Equal(t, "lp-1", res[0].Name)
}

// TestDeleteLoadpointDisabledNilInstance ensures deleteLoadpointHandler does not
// dereference a nil instance when deleting a disabled loadpoint.
func TestDeleteLoadpointDisabledNilInstance(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	conf, err := config.AddConfig(templates.Loadpoint,
		map[string]any{"charger": "wallbox", "title": "Garage"},
		config.WithProperties(config.Properties{Disable: true}),
	)
	require.NoError(t, err)

	var instance loadpoint.API // nil: disabled loadpoint has no live instance
	dev := config.NewConfigurableDevice(&conf, instance, nil)
	require.NoError(t, config.Loadpoints().Add(dev))
	t.Cleanup(func() { _ = config.Loadpoints().Delete(config.NameForID(conf.ID)) })

	req := httptest.NewRequest(http.MethodDelete, "/", nil)
	req = mux.SetURLVars(req, map[string]string{"id": strconv.Itoa(conf.ID)})
	rec := httptest.NewRecorder()

	require.NotPanics(t, func() {
		deleteLoadpointHandler(deleteCircuitTestSite{})(rec, req)
	})
	assert.Equal(t, http.StatusOK, rec.Code)
}

// deleting a loadpoint deletes its charger and the devices the charger owns through template params
func TestDeleteLoadpointCascadesChargerRefs(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	config.Reset()

	relay, err := config.AddConfig(templates.Charger, map[string]any{"template": "demo-switch"}, config.WithProperties(config.Properties{Type: "template"}))
	require.NoError(t, err)
	require.NoError(t, config.Chargers().Add(config.NewConfigurableDevice[api.Charger](&relay, nil, nil)))

	charger, err := config.AddConfig(templates.Charger, map[string]any{
		"template": "sgready-relays",
		"boost":    config.NameForID(relay.ID),
	}, config.WithProperties(config.Properties{Type: "template"}))
	require.NoError(t, err)
	require.NoError(t, config.Chargers().Add(config.NewConfigurableDevice[api.Charger](&charger, nil, nil)))

	lpConf, err := config.AddConfig(templates.Loadpoint, map[string]any{"charger": config.NameForID(charger.ID), "title": "Heat pump"})
	require.NoError(t, err)
	lp := loadpoint.NewMockAPI(gomock.NewController(t))
	lp.EXPECT().GetChargerRef().Return(config.NameForID(charger.ID)).AnyTimes()
	lp.EXPECT().GetMeterRef().Return("").AnyTimes()
	lp.EXPECT().GetTempSensorRef().Return("").AnyTimes()
	lp.EXPECT().SetChargerRef("").AnyTimes()
	require.NoError(t, config.Loadpoints().Add(config.NewConfigurableDevice[loadpoint.API](&lpConf, lp, nil)))

	req := httptest.NewRequest(http.MethodDelete, "/", nil)
	req = mux.SetURLVars(req, map[string]string{"id": strconv.Itoa(lpConf.ID)})
	rec := httptest.NewRecorder()
	deleteLoadpointHandler(deleteCircuitTestSite{})(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	for _, id := range []int{charger.ID, relay.ID} {
		_, err := config.Chargers().ByName(config.NameForID(id))
		assert.ErrorIs(t, err, config.ErrNotFound)
	}
}

// references take effect on restart, the config api returns what has been stored
func TestLoadpointConfigReturnsStoredReferences(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	config.Reset()
	t.Cleanup(config.Reset)

	ctrl := gomock.NewController(t)
	oldCircuit := api.NewMockCircuit(ctrl)
	require.NoError(t, config.Circuits().Add(config.NewStaticDevice(config.Named{Name: "old"}, api.Circuit(oldCircuit))))
	require.NoError(t, config.Vehicles().Add(config.NewStaticDevice(config.Named{Name: "old"}, api.Vehicle(api.NewMockVehicle(ctrl)))))
	require.NoError(t, config.Chargers().Add(config.NewStaticDevice(config.Named{Name: "wallbox"}, api.Charger(api.NewMockCharger(ctrl)))))

	request := func(h http.HandlerFunc, ref string) []byte {
		body := fmt.Sprintf(`{"charger":"wallbox","circuit":%[1]q,"vehicle":%[1]q,"phasesConfigured":3,"minCurrent":6,"maxCurrent":16}`, ref)
		req := mux.SetURLVars(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), map[string]string{"id": "1"})
		rec := httptest.NewRecorder()
		h(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return rec.Body.Bytes()
	}

	request(newLoadpointHandler(), "old")
	request(updateLoadpointHandler(), "new")

	var res loadpointFullConfig
	require.NoError(t, json.Unmarshal(request(loadpointConfigHandler(), ""), &res))
	assert.Equal(t, "new", res.Circuit)
	assert.Equal(t, "new", res.Vehicle)

	// running loadpoint is untouched
	dev, err := config.Loadpoints().ByName(config.NameForID(1))
	require.NoError(t, err)
	assert.Same(t, oldCircuit, dev.Instance().GetCircuit())
}

func TestDeleteLoadpointEndsContext(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	config.Reset()
	t.Cleanup(config.Reset)

	charger := api.NewMockCharger(gomock.NewController(t))
	charger.EXPECT().Enabled().Return(false, nil)
	require.NoError(t, config.Chargers().Add(config.NewStaticDevice(config.Named{Name: "wallbox"}, api.Charger(charger))))

	request := func(h http.HandlerFunc) {
		body := `{"charger":"wallbox","phasesConfigured":3,"minCurrent":6,"maxCurrent":16}`
		req := mux.SetURLVars(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), map[string]string{"id": "1"})
		rec := httptest.NewRecorder()
		h(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}

	request(newLoadpointHandler())
	instance := config.Loadpoints().Devices()[0].Instance()
	request(deleteLoadpointHandler(deleteCircuitTestSite{}))

	// nobody receives, publishing blocks unless the context has ended
	instance.(*core.Loadpoint).Prepare(new(core.Site), make(chan util.Param), nil, nil)
}
