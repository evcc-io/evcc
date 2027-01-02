package jq

import (
	"testing"

	"github.com/itchyny/gojq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWindow(t *testing.T) {
	slots := `[[0, 1, 5], [1, 2, 1], [2, 3, 3], [3, 4, 1], [4, 5, 3, 1]]`

	window := func(start, end, average float64) any {
		return map[string]any{"start": start, "end": end, "average": average}
	}

	for _, tc := range []struct {
		name, query, input string
		expected           any
	}{
		{"first of equal values", `min_window(1)`, slots, window(1, 2, 1)},
		{"min", `min_window(3)`, slots, window(1, 4, 5.0/3)},
		{"max", `max_window(2)`, slots, window(0, 2, 3)},
		{"all slots", `min_window(5)`, slots, window(0, 5, 2.6)},
		{"negative", `min_window(1)`, `[[0, 1, 0], [1, 2, -1]]`, window(1, 2, -1)},
		{"gap", `min_window(2)`, `[[0, 1, 5], [1, 2, 1], [3, 4, 1], [4, 5, 2]]`, window(3, 5, 1.5)},
		{"only gaps", `min_window(2)`, `[[0, 1, 5], [2, 3, 1]]`, nil},
		{"not enough slots", `min_window(6)`, slots, nil},
		{"empty", `min_window(1)`, `[]`, nil},
		{"null", `min_window(1)`, `null`, nil},
		{"selected", `[.[] | select(.[0] >= 2)] | max_window(1)`, slots, window(2, 3, 3)},
		{"avg", `map(.[2]) | avg`, slots, 2.6},
		{"avg empty", `avg`, `[]`, nil},
		{"avg null", `avg`, `null`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query, err := gojq.Parse(tc.query)
			require.NoError(t, err)
			require.NoError(t, Validate(query))

			res, err := Query(query, []byte(tc.input))
			require.NoError(t, err)
			assert.Equal(t, tc.expected, res)
		})
	}
}

func TestWindowInvalid(t *testing.T) {
	for _, tc := range []struct{ query, input string }{
		{`min_window(0)`, `[[0, 1, 5]]`},
		{`min_window(-1)`, `[[0, 1, 5]]`},
		{`min_window(1.5)`, `[[0, 1, 5]]`},
		{`max_window("1")`, `[[0, 1, 5]]`},
		{`min_window(1)`, `"foo"`},
		{`min_window(1)`, `[1]`},
		{`min_window(1)`, `[[0, 1]]`},
		{`min_window(1)`, `[[0, 1, "foo"]]`},
		{`avg`, `1`},
		{`avg`, `["foo"]`},
	} {
		t.Run(tc.query+" "+tc.input, func(t *testing.T) {
			query, err := gojq.Parse(tc.query)
			require.NoError(t, err)

			_, err = Query(query, []byte(tc.input))
			assert.Error(t, err)
		})
	}
}
