package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/db"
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
	dev := config.NewConfigurableDevice(&conf, instance)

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
	dev := config.NewConfigurableDevice(&conf, instance)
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
	require.NoError(t, config.Chargers().Add(config.NewConfigurableDevice[api.Charger](&relay, nil)))

	charger, err := config.AddConfig(templates.Charger, map[string]any{
		"template": "sgready-relays",
		"boost":    config.NameForID(relay.ID),
	}, config.WithProperties(config.Properties{Type: "template"}))
	require.NoError(t, err)
	require.NoError(t, config.Chargers().Add(config.NewConfigurableDevice[api.Charger](&charger, nil)))

	lpConf, err := config.AddConfig(templates.Loadpoint, map[string]any{"charger": config.NameForID(charger.ID), "title": "Heat pump"})
	require.NoError(t, err)
	lp := loadpoint.NewMockAPI(gomock.NewController(t))
	lp.EXPECT().GetChargerRef().Return(config.NameForID(charger.ID)).AnyTimes()
	lp.EXPECT().GetMeterRef().Return("").AnyTimes()
	lp.EXPECT().GetTempSensorRef().Return("").AnyTimes()
	lp.EXPECT().SetChargerRef("").AnyTimes()
	require.NoError(t, config.Loadpoints().Add(config.NewConfigurableDevice[loadpoint.API](&lpConf, lp)))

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
	circuits := make(map[string]api.Circuit)
	for _, name := range []string{"garage", "home"} {
		circuits[name] = api.NewMockCircuit(ctrl)
		require.NoError(t, config.Circuits().Add(config.NewStaticDevice(config.Named{Name: name}, circuits[name])))
		require.NoError(t, config.Vehicles().Add(config.NewStaticDevice(config.Named{Name: name}, api.Vehicle(api.NewMockVehicle(ctrl)))))
	}
	require.NoError(t, config.Chargers().Add(config.NewStaticDevice(config.Named{Name: "wallbox"}, api.Charger(api.NewMockCharger(ctrl)))))

	request := func(h http.HandlerFunc, id int, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req = mux.SetURLVars(req, map[string]string{"id": strconv.Itoa(id)})
		rec := httptest.NewRecorder()
		h(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return rec
	}

	const body = `"title":"Carport","charger":"wallbox","defaultMode":"off","phasesConfigured":3,"minCurrent":6,"maxCurrent":16`

	var created struct{ ID int }
	rec := request(newLoadpointHandler(), 0, `{`+body+`,"circuit":"garage","vehicle":"garage"}`)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))

	for _, ref := range []string{"home", ""} {
		request(updateLoadpointHandler(), created.ID, `{`+body+`,"circuit":"`+ref+`","vehicle":"`+ref+`"}`)

		var res loadpointFullConfig
		rec := request(loadpointConfigHandler(), created.ID, "")
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
		assert.Equal(t, ref, res.Circuit)
		assert.Equal(t, ref, res.Vehicle)
		assert.Equal(t, "wallbox", res.Charger)

		var list []loadpointFullConfig
		rec = request(loadpointsConfigHandler(), 0, "")
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
		assert.Equal(t, []loadpointFullConfig{res}, list)
	}

	// running loadpoint is untouched
	dev, err := config.Loadpoints().ByName(config.NameForID(created.ID))
	require.NoError(t, err)
	assert.Same(t, circuits["garage"], dev.Instance().GetCircuit())
}
