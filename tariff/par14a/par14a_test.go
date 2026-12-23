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
	years, err := load()
	require.NoError(t, err)
	require.NotEmpty(t, years)

	for i, data := range years {
		assert.NotEmpty(t, data.Operators)
		if i > 0 {
			assert.Greater(t, data.Year, years[i-1].Year)
		}
	}
}

func TestLookup(t *testing.T) {
	sheets, err := Lookup("7156")
	require.NoError(t, err)
	assert.Equal(t, 2026, sheets.ForYear(2026).Year)
	assert.Equal(t, 2027, sheets.ForYear(2027).Year)

	_, err = Lookup("foo")
	require.Error(t, err)
}

func TestForYear(t *testing.T) {
	sheets := Sheets{{Year: 2026}, {Year: 2028}}
	assert.Equal(t, 2026, sheets.ForYear(2025).Year, "first")
	assert.Equal(t, 2026, sheets.ForYear(2026).Year)
	assert.Equal(t, 2026, sheets.ForYear(2027).Year, "closest earlier")
	assert.Equal(t, 2028, sheets.ForYear(2030).Year, "latest")
	assert.Zero(t, Sheets(nil).ForYear(2026))
}

// price resolves zones like tariff.embed does, later zones win
func price(t *testing.T, specs []fixed.ZoneSpec, charges float64, ts time.Time) float64 {
	zones, err := fixed.ParseZones(specs)
	require.NoError(t, err)

	hm := fixed.HourMin{Hour: ts.Hour(), Min: ts.Minute()}
	z := zones.ForDayAndMonth(fixed.Day(ts.Weekday()), fixed.Month(ts.Month()-1))
	for _, z := range slices.Backward(z) {
		if z.Hours.Contains(hm) {
			return z.Price
		}
	}
	return charges
}

func TestDisplay(t *testing.T) {
	assert.Equal(t, "23:00-06:00", display("00:00-06:00,23:00-00:00"))
	assert.Equal(t, "23:00-06:45", display("23:00-00:00,00:00-06:45"))
	assert.Equal(t, "10:00-12:00,22:00-03:00", display("00:00-03:00,10:00-12:00,22:00-00:00"))
	assert.Equal(t, "17:00-20:00", display("17:00-20:00"))
	assert.Equal(t, allDay, display(allDay))
}

func TestZones(t *testing.T) {
	op := Operator{
		Standard: 10,
		Module3: &Module3{
			HT: 15, ST: 11, NT: 3,
			Quarters: [4]Quarter{
				{HT: "17:00-20:00", NT: "00:00-06:00,23:00-00:00"},
				{NT: allDay},
				{},
				{HT: "17:00-20:00", NT: "00:00-06:00,23:00-00:00"},
			},
		},
	}

	assert.Equal(t, []Period{
		{Months: "jan,feb,mar,oct,nov,dec", quarter: op.Module3.Quarters[0], Tiers: []Tier{
			{Name: "peak", Price: 0.15, Hours: "17:00-20:00"},
			{Name: "offpeak", Price: 0.03, Hours: "23:00-06:00"},
			{Name: "standard", Price: 0.11},
		}},
		{Months: "apr,may,jun", quarter: op.Module3.Quarters[1], Tiers: []Tier{
			{Name: "offpeak", Price: 0.03},
		}},
		{Months: "jul,aug,sep", Tiers: []Tier{
			{Name: "standard", Price: 0.10},
		}},
	}, op.Periods())

	zones := op.zones()
	for _, tc := range []struct {
		ts       time.Time
		expected float64
	}{
		{time.Date(2027, 2, 1, 18, 0, 0, 0, time.Local), 0.15},  // peak
		{time.Date(2027, 2, 1, 12, 0, 0, 0, time.Local), 0.11},  // standard deviating from regular fee
		{time.Date(2027, 2, 1, 23, 30, 0, 0, time.Local), 0.03}, // off-peak before midnight
		{time.Date(2027, 12, 31, 5, 0, 0, 0, time.Local), 0.03}, // off-peak after midnight
		{time.Date(2027, 5, 1, 18, 0, 0, 0, time.Local), 0.03},  // off-peak all day
		{time.Date(2027, 8, 1, 18, 0, 0, 0, time.Local), 0.10},  // inactive quarter
	} {
		assert.InDelta(t, tc.expected, price(t, zones, op.Charges(), tc.ts), 1e-9, tc.ts)
	}

	assert.Empty(t, Operator{Standard: 10}.zones())
}
