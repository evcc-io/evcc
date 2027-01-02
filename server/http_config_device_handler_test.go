package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/site"
	"github.com/evcc-io/evcc/db"
	hemsapi "github.com/evcc-io/evcc/hems/hems"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/gorilla/mux"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type deleteCircuitTestSite struct {
	site.API
	gridMeterRef string
}

func (s deleteCircuitTestSite) GetGridMeterRef() string {
	return s.gridMeterRef
}

func (s deleteCircuitTestSite) GetPVMeterRefs() []string       { return nil }
func (s deleteCircuitTestSite) GetBatteryMeterRefs() []string  { return nil }
func (s deleteCircuitTestSite) GetAuxMeterRefs() []string      { return nil }
func (s deleteCircuitTestSite) GetExtMeterRefs() []string      { return nil }
func (s deleteCircuitTestSite) GetConsumerMeterRefs() []string { return nil }

func TestDeleteCircuitMeter(t *testing.T) {
	tests := []struct {
		name         string
		gridMeterRef bool
		wantMeter    bool
	}{
		{
			name:      "dedicated meter",
			wantMeter: false,
		},
		{
			name:         "grid meter",
			gridMeterRef: true,
			wantMeter:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, db.NewInstance("sqlite", ":memory:"))
			config.Reset()

			meterConfig, err := config.AddConfig(templates.Meter, map[string]any{"type": "custom"})
			require.NoError(t, err)
			var meterInstance api.Meter
			require.NoError(t, config.Meters().Add(config.NewConfigurableDevice(&meterConfig, meterInstance, nil)))

			circuitConfig, err := config.AddConfig(templates.Circuit, map[string]any{
				"meter": config.NameForID(meterConfig.ID),
			})
			require.NoError(t, err)
			var circuitInstance api.Circuit
			require.NoError(t, config.Circuits().Add(config.NewConfigurableDevice(&circuitConfig, circuitInstance, nil)))

			gridMeterRef := ""
			if tt.gridMeterRef {
				gridMeterRef = config.NameForID(meterConfig.ID)
			}
			testSite := deleteCircuitTestSite{gridMeterRef: gridMeterRef}
			req := httptest.NewRequest(http.MethodDelete, "/", nil)
			req = mux.SetURLVars(req, map[string]string{"class": "circuit", "id": strconv.Itoa(circuitConfig.ID)})
			rec := httptest.NewRecorder()

			deleteDeviceHandler(testSite)(rec, req)

			assert.Equal(t, http.StatusOK, rec.Code)
			_, err = config.Circuits().ByName(config.NameForID(circuitConfig.ID))
			assert.Error(t, err)
			_, err = config.Meters().ByName(config.NameForID(meterConfig.ID))
			if tt.wantMeter {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

func TestDeviceConfigMapCustomYamlRedacted(t *testing.T) {
	const yamlStr = "type: template\ntemplate: foo\nmaxPower: 2760\npassword: secret123\n"

	dev := config.NewConfigurableDevice[api.Charger](&config.Config{
		ID:         1,
		Class:      templates.Charger,
		Properties: config.Properties{Type: "custom"},
		Data:       map[string]any{"yaml": yamlStr, "password": "secret123"},
	}, nil, nil)

	for hidePrivate, want := range map[bool]string{false: "secret123", true: "*****"} {
		dc, err := deviceConfigMap(templates.Charger, dev, hidePrivate)
		require.NoError(t, err)

		conf := dc["config"].(map[string]any)
		assert.Contains(t, conf["yaml"], "password: "+want)
		assert.Contains(t, conf["yaml"], "maxPower: 2760")
		assert.Equal(t, want, conf["password"])
	}
}

func TestDeviceConfigMapDeprecated(t *testing.T) {
	deprecated, ok := lo.Find(templates.ByClass(templates.Vehicle, templates.WithDeprecated()), func(t templates.Template) bool {
		return t.Deprecated
	})
	require.True(t, ok)

	for name, want := range map[string]any{
		deprecated.Template: true,
		"offline":           nil,
		"does-not-exist":    nil,
	} {
		dev := config.NewStaticDevice[api.Vehicle](config.Named{
			Name:  "car",
			Type:  typeTemplate,
			Other: map[string]any{"template": name},
		}, nil)

		dc, err := deviceConfigMap(templates.Vehicle, dev, false)
		require.NoError(t, err)
		assert.Equal(t, want, dc["deprecated"], name)
	}
}

// a device referencing other devices through template params owns them:
// they are deleted together with it, and deleting one of them clears the reference
func TestDeleteDeviceRefs(t *testing.T) {
	setup := func(t *testing.T) (relay, parent config.Config) {
		require.NoError(t, db.NewInstance("sqlite", ":memory:"))
		config.Reset()

		relay, err := config.AddConfig(templates.Charger, map[string]any{"template": "demo-switch"}, config.WithProperties(config.Properties{Type: "template"}))
		require.NoError(t, err)
		require.NoError(t, config.Chargers().Add(config.NewConfigurableDevice[api.Charger](&relay, nil, nil)))

		parent, err = config.AddConfig(templates.Charger, map[string]any{
			"template": "sgready-relays",
			"boost":    config.NameForID(relay.ID),
		}, config.WithProperties(config.Properties{Type: "template"}))
		require.NoError(t, err)
		require.NoError(t, config.Chargers().Add(config.NewConfigurableDevice[api.Charger](&parent, nil, nil)))

		return relay, parent
	}

	deleteCharger := func(t *testing.T, id int) {
		req := httptest.NewRequest(http.MethodDelete, "/", nil)
		req = mux.SetURLVars(req, map[string]string{"class": "charger", "id": strconv.Itoa(id)})
		rec := httptest.NewRecorder()
		deleteDeviceHandler(deleteCircuitTestSite{})(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}

	t.Run("parent delete cascades", func(t *testing.T) {
		relay, parent := setup(t)
		deleteCharger(t, parent.ID)

		_, err := config.Chargers().ByName(config.NameForID(parent.ID))
		assert.ErrorIs(t, err, config.ErrNotFound)
		_, err = config.Chargers().ByName(config.NameForID(relay.ID))
		assert.ErrorIs(t, err, config.ErrNotFound)
		_, err = config.ConfigByID(relay.ID)
		assert.Error(t, err, "relay row removed")
	})

	t.Run("sub-device delete clears reference", func(t *testing.T) {
		relay, parent := setup(t)
		deleteCharger(t, relay.ID)

		dev, err := config.Chargers().ByName(config.NameForID(parent.ID))
		require.NoError(t, err)
		assert.Nil(t, dev.Config().Property("boost"))

		stored, err := config.ConfigByID(parent.ID)
		require.NoError(t, err)
		assert.NotContains(t, stored.Data, "boost")
	})
}

type hemsTestSite struct {
	deleteCircuitTestSite
	hems      *api.HEMS
	published *any
}

func (s hemsTestSite) GetHEMS() api.HEMS     { return *s.hems }
func (s hemsTestSite) SetHEMS(hems api.HEMS) { *s.hems = hems }
func (s hemsTestSite) Publish(key string, val any) {
	if s.published != nil {
		*s.published = val
	}
}

type testHems struct {
	api.HEMS
	run     chan struct{}
	updated *func()
}

func (h testHems) Run() { close(h.run) }

func (h testHems) SetUpdated(f func()) {
	if h.updated != nil {
		*h.updated = f
	}
}

func (h testHems) CurtailedPercent() *int        { return new(50) }
func (h testHems) MaxConsumptionPower() *float64 { return nil }
func (h testHems) MaxProductionPower() *float64  { return nil }

func TestHemsRuntime(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	config.Reset()

	conf, err := config.AddConfig(templates.Hems, map[string]any{}, config.WithProperties(config.Properties{Type: "custom"}))
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	var onUpdate func()
	instance := testHems{run: make(chan struct{}), updated: &onUpdate}
	require.NoError(t, config.Hems().Add(config.NewConfigurableDevice[hemsapi.API](&conf, instance, cancel)))

	var published any
	site := hemsTestSite{hems: new(api.HEMS), published: &published}

	applyHems(site, conf.ID)
	assert.Equal(t, api.HEMS(instance), *site.hems)
	select {
	case <-instance.run:
	case <-time.After(time.Second):
		t.Fatal("hems not started")
	}

	// status is republished when the hems updates
	require.NotNil(t, onUpdate)
	onUpdate()
	status, err := json.Marshal(published)
	require.NoError(t, err)
	assert.JSONEq(t, `{"config":{"configured":true},"status":{"curtailed":50}}`, string(status))

	// update stops the previous instance
	ctx2, cancel2 := context.WithCancel(t.Context())
	updated := testHems{run: make(chan struct{})}
	factory := func(context.Context, string, map[string]any) (hemsapi.API, error) { return updated, nil }
	require.NoError(t, updateDevice(ctx2, cancel2, conf.ID, templates.Hems, configReq{Yaml: "foo: bar"}, factory, config.Hems(), false))
	applyHems(site, conf.ID)
	require.Error(t, ctx.Err(), "updated hems not stopped")
	require.NoError(t, ctx2.Err())
	assert.Equal(t, api.HEMS(updated), *site.hems)

	req := httptest.NewRequest(http.MethodDelete, "/", nil)
	req = mux.SetURLVars(req, map[string]string{"class": "hems", "id": strconv.Itoa(conf.ID)})
	rec := httptest.NewRecorder()
	deleteDeviceHandler(site)(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Nil(t, *site.hems)
	require.Error(t, ctx2.Err(), "deleted hems not stopped")
}
