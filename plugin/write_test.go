package plugin

import (
	"context"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/require"
)

type writeRecorder struct {
	ints   []int64
	floats []float64
}

func (r *writeRecorder) IntSetter(string) (func(int64) error, error) {
	return func(v int64) error {
		r.ints = append(r.ints, v)
		return nil
	}, nil
}

func (r *writeRecorder) FloatSetter(string) (func(float64) error, error) {
	return func(v float64) error {
		r.floats = append(r.floats, v)
		return nil
	}, nil
}

var recorder = new(writeRecorder)

func init() {
	registry.AddCtx("write-test-recorder", func(context.Context, map[string]any) (Plugin, error) {
		return recorder, nil
	})
}

func TestWrite(t *testing.T) {
	*recorder = writeRecorder{}

	cfg := func(get map[string]any) *Config {
		return &Config{Source: "write", Other: map[string]any{
			"get": get,
			"set": map[string]any{"source": "write-test-recorder"},
		}}
	}
	value := func(v string) map[string]any {
		return map[string]any{"source": "default", "value": v}
	}

	// the passed value is ignored, the value read from get is written
	setInt, err := cfg(value("3680.5")).IntSetter(t.Context(), "mode")
	require.NoError(t, err)
	require.NoError(t, setInt(1))
	require.Equal(t, []int64{3681}, recorder.ints)

	setFloat, err := cfg(value("3680.5")).FloatSetter(t.Context(), "mode")
	require.NoError(t, err)
	require.NoError(t, setFloat(1))
	require.Equal(t, []float64{3680.5}, recorder.floats)

	// value missing and default fails: the write fails, nothing is written
	setInt, err = cfg(map[string]any{
		"source":  "default",
		"default": map[string]any{"source": "error", "error": "ErrNotAvailable"},
	}).IntSetter(t.Context(), "mode")
	require.NoError(t, err)
	require.ErrorIs(t, setInt(1), api.ErrNotAvailable)
	require.Len(t, recorder.ints, 1)

	// invalid or missing get fails on creation
	_, err = cfg(value("invalid")).IntSetter(t.Context(), "mode")
	require.Error(t, err)

	_, err = cfg(nil).IntSetter(t.Context(), "mode")
	require.Error(t, err)

	// missing set fails on creation
	c := cfg(value("1"))
	delete(c.Other, "set")
	_, err = c.IntSetter(t.Context(), "mode")
	require.Error(t, err)
}
