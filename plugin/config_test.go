package plugin

import (
	"math"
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

func TestNumericRangeCheck(t *testing.T) {
	min, max := 0.0, 1000.0
	r := NumericRange{Min: &min, Max: &max}

	assert.NoError(t, r.check(500))
	assert.Error(t, r.check(math.NaN()))
	assert.Error(t, r.check(math.Inf(1)))
	assert.Error(t, r.check(math.Inf(-1)))
	assert.Error(t, r.check(-1))
	assert.Error(t, r.check(1001))

	assert.NoError(t, r.checkInt(500))
	assert.Error(t, r.checkInt(math.MinInt64))
	assert.Error(t, r.checkInt(math.MaxInt64))
}

func TestNumericRangeValidate(t *testing.T) {
	min, max := 1000.0, 0.0
	r := NumericRange{Min: &min, Max: &max}
	assert.Error(t, r.validate())

	c := Config{
		Source: "default",
		Other:  map[string]any{"value": "42"},
		Range:  &r,
	}

	_, err := c.FloatGetter(t.Context())
	assert.Error(t, err)

	_, err = c.IntGetter(t.Context())
	assert.Error(t, err)
}
