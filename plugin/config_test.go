package plugin

import (
	"testing"

	"github.com/stretchr/testify/assert"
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

func TestConfigRange(t *testing.T) {
	min, max := 0.0, 1000.0

	c := Config{
		Source: "default",
		Other:  map[string]any{"value": "42"},
		Range:  &NumericRange{Min: &min, Max: &max},
	}

	g, err := c.FloatGetter(t.Context())
	assert.NoError(t, err)
	v, err := g()
	assert.NoError(t, err)
	assert.Equal(t, 42.0, v)

	i, err := c.IntGetter(t.Context())
	assert.NoError(t, err)
	iv, err := i()
	assert.NoError(t, err)
	assert.Equal(t, int64(42), iv)

	c.Other["value"] = "100000"

	g, err = c.FloatGetter(t.Context())
	assert.NoError(t, err)
	_, err = g()
	assert.Error(t, err)

	c.Other["value"] = "-1"

	g, err = c.FloatGetter(t.Context())
	assert.NoError(t, err)
	_, err = g()
	assert.Error(t, err)
}
