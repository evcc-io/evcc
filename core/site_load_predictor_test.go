package core

import (
	"slices"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/metrics"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	"github.com/jinzhu/now"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestApplyTemperatureCorrection(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	now := time.Now().Truncate(15 * time.Minute)

	mockTariff := api.NewMockTariff(ctrl)

	rates := []api.Rate{}

	// Past 7 days - create slots for ALL hours to ensure historical data exists
	for day := -7; day < 0; day++ {
		for hour := range 24 {
			for slot := range 4 {
				baseTime := now.AddDate(0, 0, day).Truncate(24 * time.Hour)
				rates = append(rates, api.Rate{
					Start: baseTime.Add(time.Duration(hour)*time.Hour + time.Duration(slot)*15*time.Minute),
					End:   baseTime.Add(time.Duration(hour)*time.Hour + time.Duration(slot+1)*15*time.Minute),
					Value: 10.0,
				})
			}
		}
	}

	// Future forecast: 12 slots (3 hours)
	// First hour: 5°C, second hour: 15°C, third hour: 20°C
	for i := range 12 {
		temp := 5.0
		switch {
		case i >= 8:
			temp = 20.0
		case i >= 4:
			temp = 15.0
		}
		rates = append(rates, api.Rate{
			Start: now.Add(time.Duration(i) * 15 * time.Minute),
			End:   now.Add(time.Duration(i+1) * 15 * time.Minute),
			Value: temp,
		})
	}

	mockTariff.EXPECT().Rates().Return(rates, nil).AnyTimes()

	site := &Site{
		log:     util.NewLogger("test"),
		tariffs: &tariff.Tariffs{Temperature: mockTariff},
	}

	profile := slices.Repeat([]float64{2.0}, 12)

	// 1. Linear scaling (binned == nil)
	result := site.applyTemperatureCorrection("test", profile, nil)

	require.Len(t, result, 12)

	// Verify correction is applied: first hour should increase, second hour should decrease
	assert.Greater(t, result[0], 2.0, "first hour should increase (colder forecast)")
	assert.Less(t, result[4], 2.0, "second hour should decrease (warmer forecast)")
	assert.Greater(t, result[0], result[4], "first hour should be higher than second hour")
	// warm forecast scales down naturally and clamps to minCorrection (10%)
	assert.InDelta(t, 0.2, result[8], 1e-6, "third hour scales to minCorrection floor")

	// 2. Temperature-binned lookup: same bins for every slot of the day, so the
	// result depends on the forecast temperature only
	bins := map[int]float64{
		5:  3.5, // 5°C forecast
		10: 2.2,
		12: 1.0,
		20: 0.8, // 20°C forecast, recorded DHW cycle
	}
	binned := make(map[int]map[int]float64)
	for slot := range 96 {
		binned[slot] = bins
	}
	resultBinned := site.applyTemperatureCorrection("test", profile, binned)
	assert.InDelta(t, 3.5, resultBinned[0], 1e-6, "binned exact match should be used directly")
	assert.Less(t, resultBinned[4], 2.0, "15°C without bin falls back to scaling")
	assert.InDelta(t, 0.8, resultBinned[8], 1e-6, "binned exact match for warm temp (>=18°C) should be used directly")
}

func TestLookupBin(t *testing.T) {
	bins := map[int]float64{
		5:  3.0,
		7:  5.0,
		10: 2.0,
		12: 4.0,
	}

	// Exact match
	val, ok := lookupBin(bins, 5.2)
	assert.True(t, ok)
	assert.InDelta(t, 3.0, val, 1e-6)

	// Adjacent ±1 interpolation (e.g. 11°C interpolates between 10°C and 12°C)
	val, ok = lookupBin(bins, 11.0)
	assert.True(t, ok)
	assert.InDelta(t, 3.0, val, 1e-6) // (2.0 + 4.0) / 2

	// Adjacent single match (e.g. 6°C matches 5°C and 7°C)
	val, ok = lookupBin(bins, 6.0)
	assert.True(t, ok)
	assert.InDelta(t, 4.0, val, 1e-6) // (3.0 + 5.0) / 2

	// Adjacent single +1 match (e.g. 4°C matches bin 5)
	val, ok = lookupBin(bins, 4.0)
	assert.True(t, ok)
	assert.InDelta(t, 3.0, val, 1e-6)

	// No match (e.g. 25°C)
	_, ok = lookupBin(bins, 25.0)
	assert.False(t, ok)

	// Nil bins
	_, ok = lookupBin(nil, 5.0)
	assert.False(t, ok)
}

func TestTileAndTrim(t *testing.T) {
	profile := make([]float64, 96)
	for i := range profile {
		profile[i] = float64(i)
	}

	res := tileAndTrim(profile, 200)
	require.Len(t, res, 200)

	firstSlot := int(time.Now().Truncate(tariff.SlotDuration).Sub(now.BeginningOfDay()) / tariff.SlotDuration)
	assert.Equal(t, float64(firstSlot), res[0], "starts at the current slot")
	assert.Equal(t, res[0], res[96], "wraps after a full day")
}

func TestExcludeDays(t *testing.T) {
	bod := now.BeginningOfDay()
	key := func(i int) string { return bod.AddDate(0, 0, -i).Format(time.DateOnly) }

	normal := func() map[string]metrics.DayClass {
		classes := make(map[string]metrics.DayClass)
		for i := 1; i <= homeClassifyDays; i++ {
			classes[key(i)] = metrics.DayNormal
		}
		return classes
	}

	t.Run("no absent days", func(t *testing.T) {
		assert.Empty(t, excludeDays(normal(), bod))
	})

	t.Run("absent and outlier days within the profile window", func(t *testing.T) {
		classes := normal()

		// 14 days vacation ending 3 days ago, one outlier, one incomplete day
		for i := 4; i < 18; i++ {
			classes[key(i)] = metrics.DayAbsent
		}
		classes[key(20)] = metrics.DayOutlier
		classes[key(21)] = metrics.DayIncomplete

		// outside the profile window
		classes[key(homeProfileDays+5)] = metrics.DayAbsent

		ex := excludeDays(classes, bod)
		assert.Len(t, ex, 15)
		assert.NotContains(t, ex, key(21), "incomplete days are kept")
		assert.NotContains(t, ex, key(homeProfileDays+5), "no days outside the profile window")
	})

	t.Run("days without data do not count towards the minimum", func(t *testing.T) {
		classes := map[string]metrics.DayClass{key(1): metrics.DayAbsent}
		for i := 2; i < 2+homeProfileMinDays-1; i++ {
			classes[key(i)] = metrics.DayNormal
		}

		assert.Empty(t, excludeDays(classes, bod))
	})

	t.Run("too few remaining days", func(t *testing.T) {
		classes := normal()
		for i := homeProfileMinDays; i <= homeProfileDays; i++ {
			classes[key(i)] = metrics.DayAbsent
		}

		assert.Empty(t, excludeDays(classes, bod))
	})
}

// vacationSite seeds 8 weeks of home energy: 3 weeks vacation ending yesterday, normal days
// before with an evening peak and, if gapHour >= 0, without readings in that hour
func vacationSite(t *testing.T, gapHour int) (*Site, *metrics.Collector) {
	t.Helper()

	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, metrics.SetupSchema())

	col, err := metrics.NewCollector(metrics.Home, metrics.Home, metrics.Home)
	require.NoError(t, err)

	var meter int
	require.NoError(t, db.Instance.Raw(`SELECT id FROM entities WHERE "group" = ? AND name = ?`, metrics.Home, metrics.Home).Scan(&meter).Error)

	bod := now.BeginningOfDay()

	for day := -homeClassifyDays; day < 0; day++ {
		// iterate wall clock slots, DST days have 92 or 100 slots
		for ts := bod.AddDate(0, 0, day); ts.Before(bod.AddDate(0, 0, day+1)); ts = ts.Add(tariff.SlotDuration) {
			energy := 0.1 // kWh per slot
			switch {
			case day >= -21:
				energy = 0.09
			case ts.Hour() == gapHour:
				continue
			case ts.Hour() == 18:
				energy = 0.5
			}

			require.NoError(t, db.Instance.Exec(`INSERT INTO meters (meter, ts, energy, return_energy) VALUES (?, ?, ?, 0)`, meter, ts.Unix(), energy).Error)
		}
	}

	site := &Site{
		log:        util.NewLogger("foo"),
		collectors: map[string]*metrics.Collector{metrics.Home: col},
	}

	return site, col
}

func TestHomeProfileExcludesVacation(t *testing.T) {
	site, col := vacationSite(t, -1)
	bod := now.BeginningOfDay()

	res, err := site.homeProfile()
	require.NoError(t, err)

	// profile only contains the 7 normal days of the 4 week window
	for i, v := range res {
		expected := 0.1 // kWh
		if i/4 == 18 {
			expected = 0.5
		}
		require.InDelta(t, expected, v, 1e-6, "slot %d", i)
	}

	// the last 12h of vacation used 4.32 of the profile's 6.4 kWh, damped by half
	assert.InDelta(t, 0.8375, site.homeLevel(res, bod), 0.01)

	// right after midnight the previous day may still be incomplete, so nothing is cached
	site.homeExclusion = nil
	ex, err := site.homeDayExclusion(col, bod.Add(tariff.SlotDuration))
	require.NoError(t, err)
	assert.Len(t, ex, 21)
	assert.Nil(t, site.homeExclusion)

	_, err = site.homeDayExclusion(col, bod.Add(time.Hour))
	require.NoError(t, err)
	require.NotNil(t, site.homeExclusion)
	assert.Len(t, site.homeExclusion.exclude, 21)
}

func TestHomeProfileFallsBackToAllDays(t *testing.T) {
	site, col := vacationSite(t, 3)
	bod := now.BeginningOfDay()

	// the excluded vacation days hold the only readings between 3 and 4 am
	ex, err := site.homeDayExclusion(col, bod.Add(time.Hour))
	require.NoError(t, err)
	require.Len(t, ex, 21)

	res, err := site.homeProfile()
	require.NoError(t, err)

	// 3 am comes from the vacation days, the evening peak from the normal days
	assert.InDelta(t, 0.09, res[3*4], 1e-6)
	assert.Greater(t, res[18*4], 0.09)
}

func TestLevelFactor(t *testing.T) {
	var profile [96]float64
	for i := range profile {
		profile[i] = 0.1
	}

	start := now.BeginningOfDay()
	slots := func(n int, energy float64) []metrics.SlotEnergy {
		res := make([]metrics.SlotEnergy, n)
		for i := range res {
			res[i] = metrics.SlotEnergy{Start: start.Add(time.Duration(i) * tariff.SlotDuration), Energy: energy}
		}
		return res
	}

	for _, tc := range []struct {
		name     string
		slots    []metrics.SlotEnergy
		expected float64
	}{
		{"as profile", slots(48, 0.1), 1},
		{"vacation", slots(48, 0.05), 0.75},
		{"clamped low", slots(48, 0), 0.65},
		{"clamped high", slots(48, 1), 1.25},
		{"half covered", slots(24, 0.05), 0.75},
		{"too few slots", slots(23, 0.05), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.InDelta(t, tc.expected, levelFactor(&profile, tc.slots), 1e-9)
		})
	}
}

func TestApplyHomeLevel(t *testing.T) {
	slots := slices.Repeat([]float64{100}, homeLevelFadeSlots+2)
	applyHomeLevel(slots, 0.5)

	assert.InDelta(t, 50, slots[0], 1e-9)
	assert.InDelta(t, 75, slots[homeLevelFadeSlots/2], 1e-9)
	assert.InDelta(t, 100, slots[homeLevelFadeSlots], 1e-9)
	assert.InDelta(t, 100, slots[homeLevelFadeSlots+1], 1e-9)

	// shorter than the fade
	short := []float64{100, 100}
	applyHomeLevel(short, 1.5)
	assert.InDelta(t, 150, short[0], 1e-9)
}

func TestSurplusOnly(t *testing.T) {
	limit := 0.2

	for _, tc := range []struct {
		name     string
		mode     api.ChargeMode
		always   api.AlwaysCharge
		limit    *float64
		planTime time.Time
		boost    int
		minSoc   int
		expected bool
	}{
		{"smart", api.ModeSmart, api.AlwaysChargeOff, nil, time.Time{}, boostDisabled, 0, true},
		{"smart above min soc", api.ModeSmart, api.AlwaysChargeOff, nil, time.Time{}, boostDisabled, 40, true},
		{"smart always charge", api.ModeSmart, api.AlwaysChargeOn, nil, time.Time{}, boostDisabled, 0, false},
		{"smart cost limit", api.ModeSmart, api.AlwaysChargeOff, &limit, time.Time{}, boostDisabled, 0, false},
		{"smart plan", api.ModeSmart, api.AlwaysChargeOff, nil, time.Now().Add(time.Hour), boostDisabled, 0, false},
		{"smart battery boost", api.ModeSmart, api.AlwaysChargeOff, nil, time.Time{}, boostStart, 0, false},
		{"smart below min soc", api.ModeSmart, api.AlwaysChargeOff, nil, time.Time{}, boostDisabled, 60, false},
		{"now", api.ModeNow, api.AlwaysChargeOff, nil, time.Time{}, boostDisabled, 0, false},
		{"off", api.ModeOff, api.AlwaysChargeOff, nil, time.Time{}, boostDisabled, 0, false},
	} {
		lp := NewLoadpoint(util.NewLogger("foo"), nil)
		lp.mode = tc.mode
		lp.alwaysCharge = tc.always
		lp.smartCostLimit = tc.limit
		lp.planTime = tc.planTime
		lp.batteryBoost = tc.boost
		lp.minSoc = tc.minSoc
		lp.vehicleSoc = 50

		assert.Equal(t, tc.expected, surplusOnly(lp), tc.name)
	}
}
