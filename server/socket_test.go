package server

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncode(t *testing.T) {
	now := time.Now()

	tc := []struct {
		in  any
		out string
	}{
		{int64(1), "1"},
		{math.NaN(), "null"},
		{float64(1.23456), "1.235"},
		{"1.2345", "\"1.2345\""},
		{time.Hour, "3600"},
		{"smart", "\"smart\""},
		{time.Time{}, "null"},
		{now, `"` + now.Format(time.RFC3339) + `"`},
	}

	for _, tc := range tc {
		out, err := encodeAsString(tc.in)
		require.NoError(t, err)
		assert.Equal(t, tc.out, out)
	}
}

func TestEncodeSlice(t *testing.T) {
	tc := []struct {
		in  any
		out string
	}{
		{[]string{"a", "b"}, `["a","b"]`},
		{[2]int64{1, 2}, `[1,2]`},
		{[]float64{1, math.NaN()}, `[1,null]`},
	}

	for _, tc := range tc {
		out, err := encodeSliceAsString(tc.in)
		require.NoError(t, err)
		assert.Equal(t, tc.out, out)
	}
}

type pairs []int

func (p pairs) MarshalJSON() ([]byte, error) {
	return []byte(`[[1,2]]`), nil
}

func TestSocketEncodeSliceMarshaler(t *testing.T) {
	assert.Equal(t, `[1,2]`, socketEncode("key", []int{1, 2}))
	assert.Equal(t, `[[1,2]]`, socketEncode("key", pairs{1, 2}))
}
