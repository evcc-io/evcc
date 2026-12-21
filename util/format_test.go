package util

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReplace(t *testing.T) {
	cases := []struct {
		k             string
		v             any
		fmt, expected string
	}{
		// regex tests
		{"foo", true, "${foo}", "true"},
		{"foo", true, "${Foo}", "true"},
		{"Foo", true, "${foo}", "true"},
		{"foo", "1", "abc${foo}${foo}", "abc11"},
		{"foo", math.Pi, "${foo:%.2f}", "3.14"},
		{"foo", math.Pi, "${foo:%.0f}%", "3%"},
		{"foo", 3, "${foo}%", "3%"},
	}

	for _, c := range cases {
		s, err := ReplaceFormatted(c.fmt, map[string]any{
			c.k: c.v,
		})

		require.NoError(t, err)
		assert.Equal(t, c.expected, s)
	}
}

func TestReplaceFormattedLocalTime(t *testing.T) {
	local := time.Local
	t.Cleanup(func() { time.Local = local })

	var err error
	time.Local, err = time.LoadLocation("Asia/Kathmandu")
	require.NoError(t, err)

	// a plan time as the api receives it
	ts := time.Date(2026, 3, 10, 18, 15, 0, 0, time.UTC)
	// both template styles
	s, err := ReplaceFormatted(`${ts} {{ .ts.Format "15:04" }}`, map[string]any{"ts": ts})
	require.NoError(t, err)
	assert.Equal(t, "2026-03-11 00:00:00 +0545 +0545 00:00", s)

	// unset
	s, err = ReplaceFormatted("${ts}", map[string]any{"ts": time.Time{}})
	require.NoError(t, err)
	assert.Equal(t, "0001-01-01 00:00:00 +0000 UTC", s)
}

func TestReplaceMulti(t *testing.T) {
	s, err := ReplaceFormatted("${foo}-${bar}", map[string]any{
		"foo": "bar",
		"bar": "baz",
	})

	if s != "bar-baz" || err != nil {
		t.Error(s, err)
	}
}

func TestReplaceNoMatch(t *testing.T) {
	s, err := ReplaceFormatted("${foo}", map[string]any{
		"bar": "baz",
	})

	if err == nil {
		t.Error(s, err)
	}
}

func TestReplaceTemplate(t *testing.T) {
	tc := []struct {
		in, out, key string
		val          any
	}{
		{`"{{ .mode }}"`, `"pv"`, "mode", "pv"},
		{`{{ printf "%.1f" .chargedEnergy }}kW`, `1.2kW`, "chargedEnergy", 1.234},
		{`{{ round .chargedEnergy 1 }}kW`, `1.2kW`, "chargedEnergy", 1.234},
		{`{{ timeRound .connectedDuration "s" }}`, `1s`, "connectedDuration", 1234 * time.Millisecond},
		{`{{ timeRound .connectedDuration "m" }}`, `21m0s`, "connectedDuration", 1234 * time.Second},
	}

	for _, tc := range tc {
		s, err := ReplaceFormatted(tc.in, map[string]any{
			tc.key: tc.val,
		})

		t.Log(s)
		if err != nil {
			t.Error(s, err)
		}

		if s != tc.out {
			t.Errorf("expected: %s, got: %s", tc.out, s)
		}
	}
}
