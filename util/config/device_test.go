package config

import (
	"context"
	"testing"

	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigurableDeviceStop(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	conf, err := AddConfig(templates.Meter, map[string]any{"foo": "bar"})
	require.NoError(t, err)

	ctx1, cancel1 := context.WithCancel(t.Context())
	dev := NewConfigurableDevice[any](&conf, 1, cancel1)

	require.NoError(t, dev.Update(map[string]any{"foo": "baz"}, 1))
	require.NoError(t, ctx1.Err(), "config update stopped the instance")

	ctx2, cancel2 := context.WithCancel(t.Context())
	require.NoError(t, dev.Replace(map[string]any{"foo": "baz"}, 2, cancel2))
	require.Error(t, ctx1.Err(), "replaced instance not stopped")
	require.NoError(t, ctx2.Err())
	assert.Equal(t, 2, dev.Instance())

	require.NoError(t, dev.Delete())
	require.Error(t, ctx2.Err(), "deleted instance not stopped")
}
