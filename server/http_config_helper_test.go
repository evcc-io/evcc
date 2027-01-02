package server

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/globalconfig"
	"github.com/evcc-io/evcc/plugin/mqtt"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// blockingMeter is an api.Meter whose CurrentPower blocks until the test ends.
type blockingMeter struct {
	done chan struct{}
}

func (m blockingMeter) CurrentPower() (float64, error) {
	<-m.done
	return 0, nil
}

// TestInstanceBoundedByContext ensures testInstance returns promptly when a
// getter blocks, bounded by the context deadline rather than the getter itself.
func TestInstanceBoundedByContext(t *testing.T) {
	done := make(chan struct{})
	defer close(done)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	testInstance(ctx, blockingMeter{done: done})
	require.Less(t, time.Since(start), 500*time.Millisecond, "testInstance must not wait for blocking getter")
}

// slowPowerMeter blocks on CurrentPower but returns TotalEnergy immediately.
type slowPowerMeter struct {
	done chan struct{}
}

func (m slowPowerMeter) CurrentPower() (float64, error) {
	<-m.done
	return 0, nil
}

func (m slowPowerMeter) TotalEnergy() (float64, error) {
	return 42, nil
}

// TestInstanceParallelProbes ensures a responsive getter returns even while a
// sibling blocks; sequential probing would starve energy behind power.
func TestInstanceParallelProbes(t *testing.T) {
	done := make(chan struct{})
	defer close(done)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	res := testInstance(ctx, slowPowerMeter{done: done})
	require.Contains(t, res, "energy", "fast getter must return despite a blocking sibling")
	require.NotContains(t, res, "power", "blocking getter must be abandoned")
}

type peakMeter struct{}

func (m peakMeter) DemandPower() (float64, error) { return 381, nil }

func (m peakMeter) PeakPower() (float64, error) { return 2589, nil }

func TestInstanceGridPeak(t *testing.T) {
	require.Equal(t, map[string]testResult{
		"demandPower": {Value: 381.0},
		"peakPower":   {Value: 2589.0},
	}, testInstance(t.Context(), peakMeter{}))
}

// asleepVehicle returns api.ErrAsleep from its getters.
type asleepVehicle struct{}

func (v asleepVehicle) Soc() (float64, error) {
	return 0, api.ErrAsleep
}

func (v asleepVehicle) Range() (int64, error) {
	return 0, api.ErrAsleep
}

// TestInstanceAsleep ensures asleep is flagged as state, not as error.
type ratedMeter struct {
	maxACPower float64
	limitsErr  error
}

func (m ratedMeter) MaxACPower() float64 { return m.maxACPower }

func (m ratedMeter) GetPowerLimits() (float64, float64, error) {
	return 3000, 4000, m.limitsErr
}

func TestInstanceRatings(t *testing.T) {
	require.Equal(t, map[string]testResult{
		"maxACPower":        {Value: 5000.0},
		"maxChargePower":    {Value: 3000.0},
		"maxDischargePower": {Value: 4000.0},
	}, testInstance(t.Context(), ratedMeter{maxACPower: 5000}))

	// unknown ratings must not fail validation
	require.Empty(t, testInstance(t.Context(), ratedMeter{limitsErr: errors.New("no value")}))
}

type failingTariff struct{}

func (t failingTariff) Rates() (api.Rates, error) { return nil, errors.New("connection refused") }

func (t failingTariff) Type() api.TariffType { return api.TariffTypePriceDynamic }

func TestInstanceTariffError(t *testing.T) {
	require.Equal(t, map[string]testResult{
		"price": {Error: "connection refused"},
	}, testInstance(t.Context(), failingTariff{}))
}

func TestInstanceAsleep(t *testing.T) {
	res := testInstance(context.Background(), asleepVehicle{})
	assert.Equal(t, testResult{Value: 0.0, Asleep: true}, res["soc"])
	assert.Equal(t, testResult{Value: int64(0), Asleep: true}, res["range"])
}

func TestConfigReqUnmarshal(t *testing.T) {
	var req configReq
	require.NoError(t, json.Unmarshal([]byte(`{
		"type": "template",
		"deviceTitle": "bar",
		"template": "foo",
		"deviceProduct": "baz",
		"property": 1}
	`), &req))
	assert.Equal(t, config.Properties{
		Type:    "template",
		Title:   "bar",
		Product: "baz",
	}, req.Properties)
	assert.Equal(t, map[string]any{
		"template": "foo",
		"property": 1.0,
	}, req.Other)
}

func TestConfigReqMarshalToMap(t *testing.T) {
	res, err := propsToMap(config.Properties{
		Type:    "type",
		Title:   "title",
		Product: "product",
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"deviceTitle":   "title",
		"deviceProduct": "product",
	}, res)

	// Disable=false is omitted (zero value)
	res, err = propsToMap(config.Properties{
		Type:  "type",
		Title: "title",
	})
	require.NoError(t, err)
	assert.NotContains(t, res, "deviceDisable")

	// Disable=true is included
	res, err = propsToMap(config.Properties{
		Type:    "type",
		Disable: true,
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"deviceDisable": true,
	}, res)
}

type testStruct struct {
	Field1 string
	Field2 int
}

type testStructWithBool struct {
	Field1 string
	Field2 int
	Field3 bool
}

func TestMergeMaskedAny(t *testing.T) {
	tests := []struct {
		old           any
		new, expected *testStruct
	}{
		{
			old:      &testStruct{"oldValue1", 24},
			new:      &testStruct{"newValue1", 42},
			expected: &testStruct{"newValue1", 42},
		},
		{
			old:      &testStruct{"oldValue1", 24},
			new:      &testStruct{masked, 42},
			expected: &testStruct{"oldValue1", 42},
		},
	}

	for _, tc := range tests {
		require.NoError(t, mergeMaskedAny(tc.old, tc.new))
		assert.Equal(t, tc.expected, tc.new)
	}

	// Test boolean field handling
	boolTests := []struct {
		old           any
		new, expected *testStructWithBool
	}{
		{
			// Boolean false should not be overwritten by true
			old:      &testStructWithBool{"oldValue", 24, true},
			new:      &testStructWithBool{"newValue", 42, false},
			expected: &testStructWithBool{"newValue", 42, false},
		},
		{
			// Boolean true should be preserved
			old:      &testStructWithBool{"oldValue", 24, false},
			new:      &testStructWithBool{"newValue", 42, true},
			expected: &testStructWithBool{"newValue", 42, true},
		},
		{
			// Masked string should be restored, boolean should not be merged
			old:      &testStructWithBool{"oldValue", 24, true},
			new:      &testStructWithBool{masked, 42, false},
			expected: &testStructWithBool{"oldValue", 42, false},
		},
	}

	for _, tc := range boolTests {
		require.NoError(t, mergeMaskedAny(tc.old, tc.new))
		assert.Equal(t, tc.expected, tc.new)
	}
}

func TestSquashedMergeMaskedAny(t *testing.T) {
	old := globalconfig.Mqtt{
		Config: mqtt.Config{
			Broker: "host",
			User:   "user",
		},
		Topic: "test",
	}
	{
		new := old
		new.User = masked

		require.NoError(t, mergeMaskedAny(old, &new))
		assert.Equal(t, "user", new.User)
	}
	{
		new := old
		new.User = "new"

		require.NoError(t, mergeMaskedAny(old, &new))
		assert.Equal(t, "new", new.User)
	}
}

func TestMergeMaskedFiltersBehavior(t *testing.T) {
	conf := map[string]any{
		"template": "demo-meter",
		"power":    200.0,
	}

	old := map[string]any{
		"template":      "demo-meter",
		"power":         100.0,
		"outdatedField": "old-value",
	}

	result, err := mergeMasked(templates.Meter, conf, old)
	require.NoError(t, err)

	assert.Equal(t, 200.0, result["power"])
	assert.Equal(t, "demo-meter", result["template"])
	assert.NotContains(t, result, "outdatedField")
}

func TestModbusClientKeyMasked(t *testing.T) {
	old := map[string]any{"template": "sunspec-inverter", "host": "foo", "clientcert": "cert", "clientkey": "key"}

	res, err := sanitizeMasked(templates.Meter, old, false)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"template": "sunspec-inverter", "host": "foo", "clientcert": masked, "clientkey": masked}, res)

	merged, err := mergeMasked(templates.Meter, res, old)
	require.NoError(t, err)
	assert.Equal(t, old, merged)

	// removed key is not shown as present
	res, err = sanitizeMasked(templates.Meter, map[string]any{"template": "sunspec-inverter", "clientkey": ""}, false)
	require.NoError(t, err)
	assert.Empty(t, res["clientkey"])
}

func TestConfigHasCriticalPlugin(t *testing.T) {
	tc := []struct {
		name string
		yaml string
		want bool
	}{
		{"script top level", "power:\n  source: script\n  cmd: echo 1", true},
		{"script case insensitive", "power:\n  Source: SCRIPT\n  cmd: echo 1", true},
		{"script nested in calc", "power:\n  source: calc\n  add:\n    - source: const\n      value: 1\n    - source: script\n      cmd: echo 1", true},
		{"script nested in sequence set", "power:\n  source: sequence\n  set:\n    - source: script\n      cmd: echo 1", true},
		{"script nested in js transformation", "power:\n  source: js\n  script: x\n  in:\n    - name: x\n      type: float\n      source: script\n      cmd: echo 1", true},
		{"js without script", "power:\n  source: js\n  script: \"x = 1\"", false},
		{"go without script", "power:\n  source: go\n  script: \"return 1\"", false},
		{"http without script", "power:\n  source: http\n  uri: http://localhost", false},
		{"plain template", "power: 100", false},
		{"script in yaml list", "- name: main\n  getmaxcurrent:\n    source: script\n    cmd: echo 1", true},
		{"benign yaml list", "- name: main\n  maxcurrent: 16", false},
		{"script with non-string sibling key", "power:\n  source: script\n  cmd: echo 1\n~: x", true},
	}

	for _, tc := range tc {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, configHasCriticalPlugin(templates.Charger, configReq{Yaml: tc.yaml}))
		})
	}

	// non-yaml custom config carried in Other
	assert.True(t, configHasCriticalPlugin(templates.Charger, configReq{
		Other: map[string]any{"power": map[string]any{"source": "script", "cmd": "echo 1"}},
	}))
	// benign template renders without a critical source
	assert.False(t, configHasCriticalPlugin(templates.Charger, configReq{
		Properties: config.Properties{Type: typeTemplate},
		Other:      map[string]any{"template": "demo-charger", "status": "A"},
	}))
	// fail closed: a template we cannot render to verify requires the admin password,
	// since force-save would persist it and instantiate it on the next start
	assert.True(t, configHasCriticalPlugin(templates.Charger, configReq{
		Properties: config.Properties{Type: typeTemplate},
		Other:      map[string]any{"template": "does-not-exist"},
	}))
}

const injectedScript = "A\nx:\n  source: script\n"

func TestConfigHasCriticalPluginRendersTemplate(t *testing.T) {
	// a param value can expand into a critical source that is only visible after
	// rendering; the raw request has no `source` key, so the guard must scan the output
	req := configReq{
		Properties: config.Properties{Type: typeTemplate},
		Other:      map[string]any{"template": "demo-charger", "status": injectedScript},
	}

	assert.False(t, valueHasCriticalSource(templates.Charger, req.Other), "raw request has no critical source")
	assert.True(t, configHasCriticalPlugin(templates.Charger, req), "rendered template exposes the source")

	// the template key is decoded case-insensitively when rendering
	req.Other = map[string]any{"Template": "demo-charger", "status": injectedScript}
	assert.True(t, configHasCriticalPlugin(templates.Charger, req), "capitalised template key")

	// params differing only in case would render in map order, so the guard and the
	// instantiation could pick different values; the renderer rejects them
	req.Other = map[string]any{"template": "demo-charger", "Status": "A", "STATUS": injectedScript}
	assert.True(t, configHasCriticalPlugin(templates.Charger, req), "ambiguous param key")

	// the param's own spelling wins deterministically, other spellings are dropped
	req.Other = map[string]any{"template": "demo-charger", "status": "A", "Status": injectedScript}
	assert.False(t, configHasCriticalPlugin(templates.Charger, req), "stale param key dropped")
	req.Other = map[string]any{"template": "demo-charger", "status": injectedScript, "Status": "A"}
	assert.True(t, configHasCriticalPlugin(templates.Charger, req), "param spelling rendered")

	// update and test of an existing device instantiate with the stored type, so the
	// request's type must not decide whether the template is rendered
	for _, typ := range []string{"", "custom"} {
		req.Properties.Type = typ
		assert.True(t, configHasCriticalPlugin(templates.Charger, req), "request type "+strconv.Quote(typ))
	}
}

func TestConfigHasCriticalPluginCustomYamlTemplate(t *testing.T) {
	// custom yaml may override the type to template
	y := "type: template\ntemplate: demo-charger\nstatus: " + strconv.Quote(injectedScript)
	req, err := decodeDeviceConfig(strings.NewReader(`{"type":"custom","yaml":`+strconv.Quote(y)+`}`), templates.Charger)
	require.NoError(t, err)

	assert.True(t, configHasCriticalPlugin(templates.Charger, req))

	// without a type override the stored type decides, so the template is rendered regardless
	y = "template: demo-charger\nstatus: " + strconv.Quote(injectedScript)
	req, err = decodeDeviceConfig(strings.NewReader(`{"type":"custom","yaml":`+strconv.Quote(y)+`}`), templates.Charger)
	require.NoError(t, err)

	assert.True(t, configHasCriticalPlugin(templates.Charger, req))
}

func TestConfigHasCriticalPluginGlobalYamlTemplate(t *testing.T) {
	// global yaml settings nest typed configs, rendered with the setting's class
	tc := []struct {
		class templates.Class
		yaml  string
	}{
		{templates.Tariff, "grid:\n  type: template\n  template: amber\n  token: x\n  siteid: x\n  tax: " + strconv.Quote("1\nx:\n  source: script\n")},
		// embedded yaml is resolved at startup
		{templates.Tariff, "grid:\n  type: custom\n  yaml: " + strconv.Quote("price:\n  source: script\n")},
		{templates.Tariff, "solar:\n- type: custom\n  yaml: " + strconv.Quote("yaml: "+strconv.Quote("price:\n  source: script\n"))},
		{templates.Tariff, "grid:\n  type: custom\n  yaml: " + strconv.Quote("? [x]\n: y\n")},
		{templates.Circuit, "- name: main\n  type: custom\n  yaml: " + strconv.Quote("meter:\n  source: script\n")},
		{templates.Circuit, "- name: main\n  Type: Template\n  template: static\n  maxcurrent: " + strconv.Quote("16\nx:\n  source: script\n")},
	}

	for _, tc := range tc {
		assert.True(t, configHasCriticalPlugin(tc.class, configReq{Yaml: tc.yaml}), tc.yaml)
	}

	assert.False(t, configHasCriticalPlugin(templates.Tariff, configReq{Yaml: "grid:\n  type: custom\n  yaml: " + strconv.Quote("price:\n  source: const\n  value: 0.3\n")}))
	assert.False(t, configHasCriticalPlugin(templates.Circuit, configReq{Yaml: "- name: main\n  type: template\n  template: static\n  maxcurrent: 16"}))
}

func TestFilterValidTemplateParams(t *testing.T) {
	conf := map[string]any{
		"template":      "generic",
		"usage":         "grid",
		"capacity":      50.0,
		"power":         100.0,
		"outdatedField": "should-be-removed",
	}

	result := filterValidTemplateParams(&templates.Template{
		Params: []templates.Param{
			{Name: "usage"},
			{Name: "power"},
			{Name: "capacity"},
		},
	}, conf)

	assert.Equal(t, "generic", result["template"], "template")
	assert.Equal(t, "grid", result["usage"], "usage")
	assert.NotContains(t, result, "outdatedField")
}
