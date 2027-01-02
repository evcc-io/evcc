package plugin

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultValue(t *testing.T) {
	p, err := NewDefaultFromConfig(t.Context(), map[string]any{
		"value":   3000,
		"default": map[string]any{"source": "error", "error": "must not be read"},
	})
	require.NoError(t, err)

	g, err := p.(IntGetter).IntGetter()
	require.NoError(t, err)

	v, err := g()
	require.NoError(t, err)
	assert.EqualValues(t, 3000, v)
}

func TestDefaultSource(t *testing.T) {
	for _, value := range []any{nil, "", 0} {
		p, err := NewDefaultFromConfig(t.Context(), map[string]any{
			"value":   value,
			"default": map[string]any{"source": "const", "value": 3680},
		})
		require.NoError(t, err)

		g, err := p.(FloatGetter).FloatGetter()
		require.NoError(t, err)

		v, err := g()
		require.NoError(t, err)
		assert.Equal(t, 3680.0, v)
	}
}

func TestDefaultReadsOnceAndRetriesErrors(t *testing.T) {
	var calls int
	p := &defaultPlugin{source: func() (float64, error) {
		calls++
		if calls == 1 {
			return 0, errors.New("boom")
		}
		return 3680, nil
	}}

	_, err := p.value()
	require.Error(t, err)

	for range 3 {
		v, err := p.value()
		require.NoError(t, err)
		assert.Equal(t, 3680.0, v)
	}
	assert.Equal(t, 2, calls)
}

func TestDefaultScaledSource(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "50")
	}))
	defer srv.Close()

	for value, expected := range map[string]float64{"": 5000, "3000": 3000} {
		p, err := NewDefaultFromConfig(t.Context(), map[string]any{
			"value":   value,
			"default": map[string]any{"source": "http", "uri": srv.URL, "scale": 100}, // 0.1 kW to W
		})
		require.NoError(t, err)

		g, err := p.(FloatGetter).FloatGetter()
		require.NoError(t, err)

		v, err := g()
		require.NoError(t, err)
		assert.Equal(t, expected, v)
	}
}

func TestDefaultDecimalSource(t *testing.T) {
	p, err := NewDefaultFromConfig(t.Context(), map[string]any{
		"default": map[string]any{"source": "const", "value": 3680.5},
	})
	require.NoError(t, err)

	g, err := p.(FloatGetter).FloatGetter()
	require.NoError(t, err)

	v, err := g()
	require.NoError(t, err)
	assert.Equal(t, 3680.5, v)
}

type failingGetter struct{ calls int }

func (f *failingGetter) read() error {
	f.calls++
	return errors.New("timeout")
}

func (f *failingGetter) FloatGetter() (func() (float64, error), error) {
	return func() (float64, error) { return 0, f.read() }, nil
}

func (f *failingGetter) IntGetter() (func() (int64, error), error) {
	return func() (int64, error) { return 0, f.read() }, nil
}

var defaultFailing = new(failingGetter)

func init() {
	registry.AddCtx("default-test-failing", func(context.Context, map[string]any) (Plugin, error) {
		return defaultFailing, nil
	})
}

func TestDefaultFailureReadsOnce(t *testing.T) {
	defaultFailing.calls = 0

	p, err := NewDefaultFromConfig(t.Context(), map[string]any{
		"default": map[string]any{"source": "default-test-failing"},
	})
	require.NoError(t, err)

	g, err := p.(FloatGetter).FloatGetter()
	require.NoError(t, err)

	_, err = g()
	require.Error(t, err)
	assert.Equal(t, 1, defaultFailing.calls)
}

func TestDefaultInvalidValues(t *testing.T) {
	for _, value := range []string{"NaN", "Inf", "-Inf"} {
		_, err := NewDefaultFromConfig(t.Context(), map[string]any{"value": value})
		assert.Error(t, err, value)
	}

	// non-finite readings are rejected and not kept
	var calls int
	p := &defaultPlugin{source: func() (float64, error) {
		calls++
		if calls == 1 {
			return math.NaN(), nil
		}
		return 3680, nil
	}}

	_, err := p.value()
	require.Error(t, err)

	v, err := p.value()
	require.NoError(t, err)
	assert.Equal(t, 3680.0, v)

	// zero readings mean unavailable and are not kept
	calls = 0
	p = &defaultPlugin{source: func() (float64, error) {
		calls++
		if calls == 1 {
			return 0, nil
		}
		return 3680, nil
	}}

	_, err = p.value()
	require.Error(t, err)

	v, err = p.value()
	require.NoError(t, err)
	assert.Equal(t, 3680.0, v)

	// values outside the int64 range are rejected
	p = &defaultPlugin{val: 1e300, read: true}
	g, err := p.IntGetter()
	require.NoError(t, err)

	_, err = g()
	assert.Error(t, err)
}

func TestDefaultMissing(t *testing.T) {
	_, err := NewDefaultFromConfig(t.Context(), map[string]any{})
	assert.Error(t, err)
}

func TestDefaultLimit(t *testing.T) {
	for _, tc := range []struct {
		value, source any
		expected      float64
	}{
		{9000, 5000, 5000},
		{2000, 5000, 2000},
		{nil, 5000, 5000},
		{9000, 0, 9000}, // limit unavailable
	} {
		p, err := NewDefaultFromConfig(t.Context(), map[string]any{
			"value":   tc.value,
			"limit":   true,
			"default": map[string]any{"source": "const", "value": tc.source},
		})
		require.NoError(t, err)

		g, err := p.(FloatGetter).FloatGetter()
		require.NoError(t, err)

		v, err := g()
		require.NoError(t, err)
		assert.Equal(t, tc.expected, v)
	}
}

func TestDefaultLimitRetriesErrors(t *testing.T) {
	var calls int
	p := &defaultPlugin{limit: 9000, source: func() (float64, error) {
		calls++
		if calls == 1 {
			return 0, errors.New("boom")
		}
		return 5000, nil
	}}

	for _, expected := range []float64{9000, 5000, 5000} {
		v, err := p.value()
		require.NoError(t, err)
		assert.Equal(t, expected, v)
	}
	assert.Equal(t, 2, calls)
}
