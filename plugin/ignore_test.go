package plugin

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIgnoreGetterError(t *testing.T) {
	readErr := errors.New("read failed: modbus: exception '2' (illegal data address), function '3'")

	for _, tc := range []struct {
		name  string
		res   float64
		err   error
		match string
		want  float64
		fails bool
	}{
		{"value", 42, nil, "illegal data address", 42, false},
		{"matching error", 42, readErr, "illegal data address", 0, false},
		{"other error", 42, readErr, "timeout", 42, true},
		{"any error", 42, readErr, "", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			get := ignoreGetterError(func() (float64, error) { return tc.res, tc.err }, tc.match)

			res, err := get()
			if tc.fails {
				assert.ErrorIs(t, err, readErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, res)
		})
	}
}

func TestIgnoreGetterConfig(t *testing.T) {
	p, err := NewIgnoreFromConfig(t.Context(), map[string]any{
		"get": map[string]any{"source": "const", "value": 7},
	})
	require.NoError(t, err)

	f, err := p.(FloatGetter).FloatGetter()
	require.NoError(t, err)
	v, err := f()
	require.NoError(t, err)
	assert.Equal(t, 7.0, v)

	i, err := p.(IntGetter).IntGetter()
	require.NoError(t, err)
	n, err := i()
	require.NoError(t, err)
	assert.Equal(t, int64(7), n)
}
