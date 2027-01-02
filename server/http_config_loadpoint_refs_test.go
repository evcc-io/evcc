package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core"
	"github.com/evcc-io/evcc/core/loadpoint"
	coresettings "github.com/evcc-io/evcc/core/settings"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// deleting a circuit before the restart must respect the stored assignment
func TestDeleteCircuitWithPendingLoadpointRef(t *testing.T) {
	for _, tc := range []struct {
		name          string
		deletePending bool
	}{
		{"delete old circuit", false},
		{"delete new circuit", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, db.NewInstance("sqlite", ":memory:"))
			config.Reset()
			t.Cleanup(config.Reset)

			ctrl := gomock.NewController(t)
			addCircuit := func() (int, string) {
				conf, err := config.AddConfig(templates.Circuit, map[string]any{})
				require.NoError(t, err)
				require.NoError(t, config.Circuits().Add(config.NewConfigurableDevice[api.Circuit](&conf, api.NewMockCircuit(ctrl), nil)))
				return conf.ID, config.NameForID(conf.ID)
			}
			oldID, oldRef := addCircuit()
			newID, newRef := addCircuit()

			require.NoError(t, config.Chargers().Add(config.NewStaticDevice(config.Named{Name: "charger"}, api.Charger(api.NewMockCharger(ctrl)))))

			refs := map[string]any{"charger": "charger", "circuit": oldRef}
			conf, err := config.AddConfig(templates.Loadpoint, refs)
			require.NoError(t, err)
			log := util.NewLogger("lp")
			lp, err := core.NewLoadpointFromConfig(t.Context(), log, coresettings.NewConfigSettingsAdapter(log, &conf), nil, refs)
			require.NoError(t, err)
			require.NoError(t, config.Loadpoints().Add(config.NewConfigurableDevice[loadpoint.API](&conf, lp, nil)))

			call := func(h http.HandlerFunc, method string, vars map[string]string, body []byte) []byte {
				req := mux.SetURLVars(httptest.NewRequest(method, "/", bytes.NewReader(body)), vars)
				rec := httptest.NewRecorder()
				h(rec, req)
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				return rec.Body.Bytes()
			}

			// assign the new circuit like the config UI does
			vars := map[string]string{"id": strconv.Itoa(conf.ID)}
			var payload map[string]any
			require.NoError(t, json.Unmarshal(call(loadpointConfigHandler(), http.MethodGet, vars, nil), &payload))
			payload["circuit"] = newRef
			body, err := json.Marshal(payload)
			require.NoError(t, err)
			call(updateLoadpointHandler(), http.MethodPut, vars, body)

			id, expected := oldID, newRef
			if tc.deletePending {
				id, expected = newID, ""
			}
			vars = map[string]string{"class": "circuit", "id": strconv.Itoa(id)}
			call(deleteDeviceHandler(deleteCircuitTestSite{}), http.MethodDelete, vars, nil)

			assert.Equal(t, expected, conf.Named().Other["circuit"])
		})
	}
}
