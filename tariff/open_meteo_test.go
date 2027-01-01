package tariff

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util/jq"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/itchyny/gojq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openMeteoConfig(params map[string]any) map[string]any {
	cfg := map[string]any{
		"template": "open-meteo", "lat": 47.06, "lon": 8.52,
		"az": 6, "dec": 30, "kwp": 1,
	}
	maps.Copy(cfg, params)
	return cfg
}

func openMeteoForecast(t *testing.T, params map[string]any, input string) (string, api.Rates) {
	t.Helper()
	instance, err := templates.RenderInstance(t.Context(), templates.Tariff, openMeteoConfig(params))
	require.NoError(t, err)
	forecast := instance.Other["forecast"].(map[string]any)
	query, err := gojq.Parse(forecast["jq"].(string))
	require.NoError(t, err)
	result, err := jq.Query(query, []byte(input))
	require.NoError(t, err)
	var rates api.Rates
	require.NoError(t, json.Unmarshal([]byte(result.(string)), &rates))
	return forecast["uri"].(string), rates
}

func TestOpenMeteoHorizonValidation(t *testing.T) {
	for _, value := range []any{
		"1", "1,2", "0,,0", "0,1,2,", "0,1,-1", "0,1,90.1", "0,1,NaN", "0,1,Inf",
		"auto", "0,foo,3", "0,1,2] | .", []any{0, 1, 2},
	} {
		_, err := templates.RenderInstance(t.Context(), templates.Tariff, openMeteoConfig(map[string]any{"horizon": value}))
		assert.ErrorContains(t, err, "horizon", "%v", value)
	}
}

func TestOpenMeteoSolarHorizon(t *testing.T) {
	tmpl := templates.Template{Render: `{{ include "open-meteo-solar-horizon" . }}`}
	defs, _, err := tmpl.RenderResult(templates.Tariff, templates.RenderModeInstance, nil)
	require.NoError(t, err)

	for _, tc := range []struct {
		expr string
		want float64
	}{
		{"horizon_elevation([0,10,20,30]; 90)", 10},
		{"horizon_elevation([0,10,20,30]; 135)", 15},
		{"horizon_elevation([0,10,20,30]; 315)", 15},
		{"horizon_elevation([5,10,20,30]; 360)", 5},
		{"horizon_elevation([range(48)]; 11.25)", 1.5},
		{"horizon_elevation([range(48), 0]; 90)", 12},
		{"horizon_elevation([range(48), 0]; 356.25)", 23.5},
		{"horizon_elevation([range(49)]; 180)", 24.5},
		{"horizon_elevation([0,10,20,0]; 180)", 20},
		{"solar_position(1797426300; 47.06; 8.52).azimuth", 204.61},
		{"solar_position(1797426300; 47.06; 8.52).elevation", 15.85},
		{"solar_position(1781589600; 47.06; 8.52).azimuth", 79.26},
		{"solar_position(1781589600; 47.06; 8.52).elevation", 22.39},
		{"500 | shaded_irradiance(400; [20,20,20]; {azimuth:180,elevation:21}; 70; 180)", 500},
		{"500 | shaded_irradiance(400; [20,20,20]; {azimuth:180,elevation:20}; 70; 180)", 100},
		{"500 | shaded_irradiance(400; [20,20,20]; {azimuth:180,elevation:19}; 71; 180)", 100},
		{"100 | shaded_irradiance(400; [20,20,20]; {azimuth:180,elevation:19}; 71; 180)", 0},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			query, err := gojq.Parse(string(defs) + "\n" + tc.expr)
			require.NoError(t, err)
			got, err := jq.Query(query, []byte("null"))
			require.NoError(t, err)
			assert.InDelta(t, tc.want, got, 0.02)
		})
	}
}

func TestOpenMeteoPVGISHorizon(t *testing.T) {
	// Only the heights at 202.5° and 210° matter for this part of the afternoon.
	profile := strings.Repeat("0,", 27) + "14.9,16" + strings.Repeat(",0", 19)
	const input = `{
		"minutely_15": {
			"time":[1797426000,1797426600,1797426900], "temperature_2m":[5,5,5],
			"global_tilted_irradiance_instant":[600,600,600], "direct_normal_irradiance_instant":[700,700,700]
		},
		"daily": {"sunrise":[1797404400], "sunset":[1797433200]}
	}`
	zurich, err := time.LoadLocation("Europe/Zurich")
	require.NoError(t, err)
	for _, horizon := range []string{profile, profile + ",0"} {
		_, rates := openMeteoForecast(t, map[string]any{"horizon": horizon, "alphatemp": 0}, input)
		require.Len(t, rates, 3)
		assert.Equal(t, 600.0, rates[0].Value)
		assert.Equal(t, 600.0, rates[1].Value)
		assert.InDelta(t, 126.3, rates[2].Value, 0.1)
		assert.Equal(t, time.Date(2026, 12, 16, 14, 15, 0, 0, zurich), rates[2].Start.In(zurich))
	}
}

func TestOpenMeteoRoofPlanes(t *testing.T) {
	// 16 December 2026, 14:05 CET. With 1 kWp and no temperature losses, watts equal W/m².
	for _, tc := range []struct {
		az, tilt, gti int
		direct        float64
	}{
		{186, 18, 449, 378.99},
		{186, 30, 570, 484.62},
		{96, 18, 185, 115.38},
		{96, 30, 143, 58.08},
		{6, 18, 70, 0},
		{6, 30, 85, 0},
	} {
		t.Run(fmt.Sprintf("%d/%d", tc.az, tc.tilt), func(t *testing.T) {
			_, rates := openMeteoForecast(t, map[string]any{
				"az": tc.az - 180, "dec": tc.tilt, "alphatemp": 0,
				"horizon": "0,0,0,0,0,5,14,20,12,5,0,0",
			}, fmt.Sprintf(`{
				"minutely_15": {"time":[1797426300], "temperature_2m":[5],
					"global_tilted_irradiance_instant":[%d], "direct_normal_irradiance_instant":[700]},
				"daily": {"sunrise":[1797404400], "sunset":[1797433200]}
			}`, tc.gti))
			require.Len(t, rates, 1)
			assert.InDelta(t, float64(tc.gti)-tc.direct, rates[0].Value, 0.02)
		})
	}
}

func TestOpenMeteoForecast(t *testing.T) {
	const input = `{
		"minutely_15": {
			"time":[1797426000,1797426900,1797427800,1797428700,1797429600,1797430500,1797464700],
			"temperature_2m":[10,10,10,10,null,10,10],
			"global_tilted_irradiance_instant":[600,600,600,600,600,null,0],
			"direct_normal_irradiance_instant":[700,700,0,null,700,700,0]
		},
		"daily": {"sunrise":[1797404400], "sunset":[1797433200]}
	}`
	uri, original := openMeteoForecast(t, nil, input)
	assert.Equal(t, "https://api.open-meteo.com/v1/forecast?latitude=47.06&longitude=8.52&azimuth=6&tilt=30&minutely_15=temperature_2m,global_tilted_irradiance_instant&daily=sunrise,sunset&forecast_days=5&timezone=GMT&timeformat=unixtime", uri)
	require.Len(t, original, 5)
	assert.Equal(t, time.Date(2026, 12, 16, 13, 0, 0, 0, time.UTC), original[0].Start)
	assert.Equal(t, original[0].Start.Add(15*time.Minute), original[0].End)
	assert.InDelta(t, 600*(1-0.004*(10+600*0.0342-25)), original[0].Value, 1e-9)

	emptyURI, empty := openMeteoForecast(t, map[string]any{"horizon": ""}, input)
	assert.Equal(t, uri, emptyURI)
	assert.Equal(t, original, empty)
	_, flat := openMeteoForecast(t, map[string]any{"horizon": "0,0,0"}, input)
	assert.Equal(t, original, flat)

	uri, shaded := openMeteoForecast(t, map[string]any{
		"horizon": "0,0,0,0,0,5,14,16,12,5,0,0", "model": "meteoswiss_icon_seamless",
	}, input)
	assert.Contains(t, uri, "global_tilted_irradiance_instant,direct_normal_irradiance_instant&")
	assert.Contains(t, uri, "&models=meteoswiss_icon_seamless")
	assert.NotContains(t, uri, "horizon")
	require.Len(t, shaded, len(original))
	assert.Equal(t, original[0], shaded[0])
	assert.Less(t, shaded[1].Value, original[1].Value)
	assert.Equal(t, original[2:], shaded[2:]) // diffuse, missing DNI and night
	assert.Zero(t, shaded[4].Value)
}

func TestOpenMeteoDamping(t *testing.T) {
	const input = `{
		"minutely_15": {
			"time":[1797411600,1797426000], "temperature_2m":[10,10],
			"global_tilted_irradiance_instant":[200,600], "direct_normal_irradiance_instant":[0,700]
		},
		"daily": {"sunrise":[1797404400], "sunset":[1797433200]}
	}`
	cfg := map[string]any{
		"horizon": "20, 20.0, 20", "dm": 20, "de": 40, "efficiency": 90,
		"kwp": 2, "alphatemp": -0.005, "rossmodel": 0.03,
	}
	_, rates := openMeteoForecast(t, cfg, input)
	require.Len(t, rates, 2)
	assert.InDelta(t, 2*200*(1-0.005*(10+200*0.03-25))*0.9*0.9, rates[0].Value, 1e-9)
	const shaded = 600 - 489.664
	assert.InDelta(t, 2*shaded*(1-0.005*(10+shaded*0.03-25))*0.8*0.9, rates[1].Value, 0.01)

	cfg["ac"] = 0.1
	_, limited := openMeteoForecast(t, cfg, input)
	require.Len(t, limited, 2)
	assert.Equal(t, 100.0, limited[1].Value)
}

func TestOpenMeteoMissingDNI(t *testing.T) {
	const input = `{
		"minutely_15": {"time":[1797426000], "temperature_2m":[10], "global_tilted_irradiance_instant":[600]},
		"daily": {"sunrise":[1797404400], "sunset":[1797433200]}
	}`
	_, original := openMeteoForecast(t, nil, input)
	_, fallback := openMeteoForecast(t, map[string]any{"horizon": "90,90,90"}, input)
	require.Len(t, original, 1)
	assert.Equal(t, original, fallback)
}
