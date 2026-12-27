package plugin

import (
	"context"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequiredConfig(t *testing.T) {
	var c Config

	_, err := c.BoolGetter(t.Context())
	assert.Error(t, err)

	_, err = c.IntSetter(t.Context(), "foo")
	assert.Error(t, err)

	c = Config{
		Source: "http",
		Other:  map[string]any{"uri": "http://localhost"},
	}

	g, err := c.BoolGetter(t.Context())
	assert.NoError(t, err)
	assert.NotNil(t, g)

	s, err := c.IntSetter(t.Context(), "foo")
	assert.NoError(t, err)
	assert.NotNil(t, s)

	c = Config{Source: "foo"}

	_, err = c.BoolGetter(t.Context())
	assert.Error(t, err)
}

func TestOptionalConfig(t *testing.T) {
	var c *Config

	g, err := c.BoolGetter(t.Context())
	assert.NoError(t, err)
	assert.Nil(t, g)

	s, err := c.IntSetter(t.Context(), "foo")
	assert.NoError(t, err)
	assert.Nil(t, s)
}

type inputRecorder struct {
	ints   []int64
	floats []float64
}

func (r *inputRecorder) IntSetter(string) (func(int64) error, error) {
	return func(v int64) error {
		r.ints = append(r.ints, v)
		return nil
	}, nil
}

func (r *inputRecorder) FloatSetter(string) (func(float64) error, error) {
	return func(v float64) error {
		r.floats = append(r.floats, v)
		return nil
	}, nil
}

var recorder = new(inputRecorder)

func init() {
	registry.AddCtx("input-test-recorder", func(context.Context, map[string]any) (Plugin, error) {
		return recorder, nil
	})
}

func TestSetterInput(t *testing.T) {
	*recorder = inputRecorder{}

	cfg := func(value string) *Config {
		return &Config{
			Source: "input-test-recorder",
			Input:  &Config{Source: "default", Other: map[string]any{"value": value}},
		}
	}

	// the passed value is ignored, the input value is written
	setInt, err := cfg("3680.5").IntSetter(t.Context(), "mode")
	require.NoError(t, err)
	require.NoError(t, setInt(1))
	require.Equal(t, []int64{3681}, recorder.ints)

	setFloat, err := cfg("3680.5").FloatSetter(t.Context(), "mode")
	require.NoError(t, err)
	require.NoError(t, setFloat(1))
	require.Equal(t, []float64{3680.5}, recorder.floats)

	// nothing is written if the input fails
	c := cfg("")
	c.Input = &Config{Source: "error", Other: map[string]any{"error": "ErrNotAvailable"}}
	setInt, err = c.IntSetter(t.Context(), "mode")
	require.NoError(t, err)
	require.ErrorIs(t, setInt(1), api.ErrNotAvailable)
	require.Len(t, recorder.ints, 1)

	// invalid input fails on creation
	_, err = cfg("invalid").IntSetter(t.Context(), "mode")
	require.Error(t, err)
}
