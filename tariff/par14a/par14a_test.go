package par14a

import (
	"slices"
	"testing"
	"time"

	"github.com/evcc-io/evcc/tariff/fixed"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad(t *testing.T) {
	data, err := Load()
	require.NoError(t, err)
	assert.NotEmpty(t, data.Operators)
}

// price resolves zones like tariff.embed does, later zones win
func price(specs []fixed.ZoneSpec, charges float64, ts time.Time) float64 {
	zones, err := fixed.ParseZones(specs)
	if err != nil {
		panic(err)
	}
	hm := fixed.HourMin{Hour: ts.Hour(), Min: ts.Minute()}
	z := zones.ForDayAndMonth(fixed.Day(ts.Weekday()), fixed.Month(ts.Month()-1))
	for _, z := range slices.Backward(z) {
		if z.Hours.Contains(hm) {
			return z.Price
		}
	}
	return charges
}

func TestZones(t *testing.T) {
	m2 := 4.0
	op := Operator{
		Standard: 10,
		Module2:  &m2,
		Module3: &Module3{
			HT: 15, ST: 11, NT: 3,
			Quarters: [4]Quarter{
				{HT: "17:00-20:00", NT: "23:00-00:00,00:00-06:00"},
				{}, {}, {},
			},
		},
	}

	zones, err := op.Zones(2, 0.30)
	require.NoError(t, err)
	assert.InDelta(t, 0.24, price(zones, 0.30, time.Date(2027, 7, 1, 12, 0, 0, 0, time.Local)), 1e-9)

	zones, err = op.Zones(3, 0.30)
	require.NoError(t, err)

	for _, tc := range []struct {
		ts       time.Time
		expected float64
	}{
		{time.Date(2027, 2, 1, 18, 0, 0, 0, time.Local), 0.35},  // HT
		{time.Date(2027, 2, 1, 12, 0, 0, 0, time.Local), 0.31},  // ST deviating from standard
		{time.Date(2027, 2, 1, 23, 30, 0, 0, time.Local), 0.23}, // NT before midnight
		{time.Date(2027, 3, 31, 5, 0, 0, 0, time.Local), 0.23},  // NT after midnight
		{time.Date(2027, 4, 1, 18, 0, 0, 0, time.Local), 0.30},  // inactive quarter
	} {
		assert.InDelta(t, tc.expected, price(zones, 0.30, tc.ts), 1e-9, tc.ts)
	}

	_, err = op.Zones(1, 0.30)
	assert.Error(t, err)
}
