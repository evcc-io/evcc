package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/stretchr/testify/require"
)

func TestError(t *testing.T) {
	res := &ClassError{
		ClassMeter,
		&DeviceError{
			"0815",
			errors.New("foo"),
		},
	}

	b, err := res.MarshalJSON()
	require.NoError(t, err)
	require.Equal(t, `{"class":"meter","device":"0815","error":"[0815] foo"}`, string(b))
}

func TestConfigureClassReportsAllDevices(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	config.Reset()

	fail := func(context.Context, string, map[string]any) (api.Meter, error) {
		return nil, errors.New("foo")
	}

	err := configureClass(templates.Meter, fail, config.Meters(), []config.Named{{Name: "a"}, {Name: "b"}})
	require.Len(t, fatalErrors(&ClassError{ClassMeter, err}), 2)
}

func TestFatalErrors(t *testing.T) {
	err := errors.Join(
		errors.Join(
			&ClassError{ClassMeter, errors.Join(
				&DeviceError{"a", errors.New("foo")},
				&DeviceError{"b", errors.New("bar")},
			)},
			&ClassError{ClassCharger, &DeviceError{"c", errors.New("baz")}},
		),
		errors.New("site"),
	)

	b, jsonErr := json.Marshal(fatalErrors(err))
	require.NoError(t, jsonErr)
	require.JSONEq(t, `[
		{"class":"meter","device":"a","error":"[a] foo"},
		{"class":"meter","device":"b","error":"[b] bar"},
		{"class":"charger","device":"c","error":"[c] baz"},
		{"error":"site"}
	]`, string(b))
}
