package core

import (
	"errors"
	"math"
	"slices"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/core/metrics"
	"github.com/evcc-io/evcc/tariff"
	"github.com/jinzhu/now"
)

const (
	// homeProfileDays is the number of days the home profile is built from
	homeProfileDays = 28
	// homeClassifyDays covers long vacations when deriving the base load for classifying days
	homeClassifyDays = 56
	// homeProfileMinDays is the minimum number of remaining days to use an excluding profile
	homeProfileMinDays = 7
	// homeExclusionSettle delays caching after midnight until the last slot of the previous day is persisted
	homeExclusionSettle = 2 * tariff.SlotDuration

	// homeLevelWindow is the measured period the home load level is derived from
	homeLevelWindow = 12 * time.Hour
	// homeLevelFadeSlots is the number of slots after which the forecast is back at the profile
	homeLevelFadeSlots = 192
	// homeLevelMin and homeLevelMax bound the measured home load level
	homeLevelMin = 0.3
	homeLevelMax = 1.5
	// homeLevelDamping is the share of the measured level deviation applied, the full level overcorrects
	homeLevelDamping = 0.5
)

// homeExclusion holds the days excluded from the home profile, computed once per day
type homeExclusion struct {
	day     time.Time // beginning of the day the exclusion was computed for
	exclude []string  // excluded local days (YYYY-MM-DD)
}

// homeProfile returns the home base load profile of the local day in kWh per 15min slot
func (site *Site) homeProfile() (*[96]float64, error) {
	col := site.collectors[metrics.Home]

	// vacation days would otherwise bias the forecast low for weeks
	exclude, err := site.homeDayExclusion(col, time.Now())
	if err != nil {
		site.log.WARN.Printf("home profile: %v, using all days", err)
	}

	from := now.BeginningOfDay().AddDate(0, 0, -homeProfileDays)

	base, err := col.EnergyProfile(from, exclude...)
	if err != nil && len(exclude) > 0 {
		// excluded days may hold the only readings of a slot
		site.log.DEBUG.Printf("home profile: %v, using all days", err)
		base, err = col.EnergyProfile(from)
	}
	return base, err
}

// homeLevel returns the ratio of the measured home energy to the profile over the last homeLevelWindow
func (site *Site) homeLevel(profile *[96]float64, ts time.Time) float64 {
	slots, err := site.collectors[metrics.Home].SlotEnergies(ts.Add(-homeLevelWindow), ts)
	if err != nil {
		site.log.WARN.Printf("home level: %v", err)
		return 1
	}
	return levelFactor(profile, slots)
}

// levelFactor returns the clamped and damped ratio of the slots' energy to the profile, 1 when less
// than half of homeLevelWindow is covered
func levelFactor(profile *[96]float64, slots []metrics.SlotEnergy) float64 {
	if len(slots) < int(homeLevelWindow/tariff.SlotDuration)/2 {
		return 1
	}

	var measured, expected float64
	for _, s := range slots {
		measured += s.Energy
		expected += profile[(s.Start.Hour()*60+s.Start.Minute())/15]
	}

	if expected <= 0 {
		return 1
	}

	k := min(max(measured/expected, homeLevelMin), homeLevelMax)

	return 1 + homeLevelDamping*(k-1)
}

// applyHomeLevel scales the slots by k, fading linearly back to the profile over homeLevelFadeSlots
func applyHomeLevel(slots []float64, k float64) {
	for i := range min(homeLevelFadeSlots, len(slots)) {
		slots[i] *= 1 + (k-1)*float64(homeLevelFadeSlots-i)/homeLevelFadeSlots
	}
}

// homeDayExclusion returns the excluded days for ts' day, cached once the previous day has settled
func (site *Site) homeDayExclusion(col *metrics.Collector, ts time.Time) ([]string, error) {
	site.homeExclusionMu.Lock()
	defer site.homeExclusionMu.Unlock()

	bod := now.With(ts).BeginningOfDay()
	if ex := site.homeExclusion; ex != nil && ex.day.Equal(bod) {
		return ex.exclude, nil
	}

	classes, err := col.ClassifyDays(bod.AddDate(0, 0, -homeClassifyDays), bod)
	if err != nil {
		return nil, err
	}

	exclude := excludeDays(classes, bod)
	if ts.Sub(bod) >= homeExclusionSettle {
		site.homeExclusion = &homeExclusion{day: bod, exclude: exclude}
	}

	if len(exclude) > 0 {
		site.log.DEBUG.Printf("home profile: excluding %d absent/outlier days: %v", len(exclude), exclude)
	}

	return exclude, nil
}

// excludeDays returns the absent and outlier days of the profile window. Nothing is excluded
// when fewer than homeProfileMinDays days with data would remain.
func excludeDays(classes map[string]metrics.DayClass, bod time.Time) []string {
	var res []string
	var kept int
	for i := 1; i <= homeProfileDays; i++ {
		key := bod.AddDate(0, 0, -i).Format(time.DateOnly)

		switch class, ok := classes[key]; {
		case !ok:
			// no data
		case class == metrics.DayAbsent || class == metrics.DayOutlier:
			res = append(res, key)
		default:
			// normal and incomplete days are kept
			kept++
		}
	}

	if kept < homeProfileMinDays {
		return nil
	}

	return res
}

// heatingDemand is the forecast demand in Wh a single heating loadpoint contributes
// to the home load
type heatingDemand struct {
	lp     loadpoint.API
	values []float64
}

// addHeatingDemand adds the forecast demand of all heating loadpoints to the home load
// in Wh and returns the contributions. Must be applied after blending the measured home
// energy, which does not contain loadpoint power.
func (site *Site) addHeatingDemand(gt []float64, minLen int) []heatingDemand {
	var res []heatingDemand

	for _, lp := range site.loadpoints {
		if lp == nil {
			continue
		}

		// skip disconnected or disabled heating loadpoints: the historical profile
		// must not be added for consumption that will not occur
		if s := lp.GetStatus(); s != api.StatusB && s != api.StatusC {
			continue
		}
		// For Continuous devices ModeOff means "normal operation" (heat pump runs
		// on its own schedule). Skip non-continuous loadpoints in ModeOff, or charging
		// from surplus only: neither draws must-serve energy.
		if !lp.chargerHasFeature(api.Continuous) && (lp.GetMode() == api.ModeOff || surplusOnly(lp)) {
			continue
		}

		var p []float64

		if profile, correct := lp.demandProfile(); profile != nil {
			p = tileAndTrim(profile[:], minLen)
			if correct {
				binned, err := lp.chargeEnergy.EnergyProfileTemperatureBinned()
				if err != nil && !errors.Is(err, metrics.ErrNoBinnedData) {
					site.log.DEBUG.Printf("temperature correction: binned profile unavailable for %s: %v", lp.GetTitle(), err)
				}
				p = site.applyTemperatureCorrection(lp.GetTitle(), p, binned)
			} else {
				site.log.DEBUG.Printf("heating demand: added daily forecast for %s (%d slots)", lp.GetTitle(), len(p))
			}
		} else if wp := lp.demandProfileWeekday(minLen); wp != nil {
			p = wp
			site.log.DEBUG.Printf("heating demand: added weekday forecast for %s (%d slots)", lp.GetTitle(), len(p))
		} else {
			continue
		}

		// profiles are kWh
		for i := range p {
			p[i] *= 1e3
		}

		for i := range min(len(gt), len(p)) {
			gt[i] += p[i]
		}

		res = append(res, heatingDemand{lp, p})
	}

	return res
}

// surplusOnly reports a loadpoint in smart mode without always charge, smart cost limit,
// plan, battery boost or min soc charging, which only ever charges from surplus
func surplusOnly(lp *Loadpoint) bool {
	if !loadpoint.SurplusFlexible(lp) || lp.GetSmartCostLimit() != nil ||
		!lp.EffectivePlanTime().IsZero() || lp.GetBatteryBoost() != boostDisabled {
		return false
	}

	lp.RLock()
	defer lp.RUnlock()

	return !lp.minSocNotReached()
}

// lookupBin returns the historical energy at the rounded forecast temperature (°C),
// falling back to the average of the adjacent ±1°C bins.
func lookupBin(bins map[int]float64, t float64) (float64, bool) {
	tempBin := int(math.Round(t))
	if val, ok := bins[tempBin]; ok {
		return val, true
	}

	valMinus, okMinus := bins[tempBin-1]
	valPlus, okPlus := bins[tempBin+1]
	if okMinus && okPlus {
		return (valMinus + valPlus) / 2, true
	}
	if okMinus {
		return valMinus, true
	}
	if okPlus {
		return valPlus, true
	}

	return 0, false
}

// applyTemperatureCorrection adjusts the heating load to the temperature forecast using the
// recorded consumption at the forecast temperature (±1°C bin), falling back to linear scaling
// where no historical data is available.
func (site *Site) applyTemperatureCorrection(lpTitle string, profile []float64, binned map[int]map[int]float64) []float64 {
	var binnedSlots, scaledSlots int
	defer func() {
		site.log.DEBUG.Printf("heating demand: added temperature forecast for %s (%d slots: %d binned, %d scaled)",
			lpTitle, len(profile), binnedSlots, scaledSlots)
	}()

	weatherTariff := site.GetTariff(api.TariffUsageTemperature)
	if weatherTariff == nil {
		site.log.WARN.Println("temperature correction: demandtemperature predictor set but no temperature tariff configured")
		return profile
	}

	rates, err := weatherTariff.Rates()
	if err != nil {
		site.log.ERROR.Printf("temperature correction: no rates available: %v", err)
		return profile
	}
	if len(rates) == 0 {
		site.log.DEBUG.Println("temperature correction: no rates available")
		return profile
	}

	const (
		tRoom         = 21.0
		minCorrection = 0.1 // warmer than expected: 10% floor for standby and DHW
		maxCorrection = 3.0 // colder than expected: caps aggressive multipliers on near-zero baselines
	)

	currentTime := time.Now()

	// average historical temperature per hour-of-day (used for linear scaling fallback)
	var pastSum [24]float64
	var pastCount [24]int

	for _, r := range rates {
		if r.Start.Before(currentTime) {
			h := r.Start.UTC().Hour()
			pastSum[h] += r.Value
			pastCount[h]++
		}
	}

	res := slices.Clone(profile)
	slotStart := currentTime.Truncate(tariff.SlotDuration)
	var logged int

	for i := range profile {
		ts := slotStart.Add(time.Duration(i) * tariff.SlotDuration)
		h := ts.UTC().Hour()
		slotInDay := (ts.Local().Hour()*60 + ts.Local().Minute()) / 15

		r, err := rates.At(ts)
		if err != nil {
			site.log.DEBUG.Printf("temperature correction: slot %s: no rate available: %v", ts.Local().Format("15:04"), err)
			continue
		}
		tFuture := r.Value

		// recorded consumption at this time of day and temperature captures non-linear
		// heat pump behaviour (COP, defrost cycles, scheduled DHW)
		if binnedVal, ok := lookupBin(binned[slotInDay], tFuture); ok {
			res[i] = binnedVal
			binnedSlots++
			if logged < 3 && binnedVal > 0 {
				site.log.DEBUG.Printf("temperature correction: slot %s (h=%02d): forecast=%.1f°C -> binned match [%d°C]=%.0fWh",
					ts.Local().Format("15:04"), h, tFuture, int(math.Round(tFuture)), binnedVal*1e3)
				logged++
			}
			continue
		}

		// fallback: degree-day scaling, factor = (T_room - T_forecast) / (T_room - T_past_avg);
		// needs past temperature data for hour h (missing after startup when the weather source only provides forecasts)
		if pastCount[h] == 0 {
			site.log.DEBUG.Printf("temperature correction: slot %s (h=%02d): no historical temperature data, leaving slot unscaled",
				ts.Local().Format("15:04"), h)
			continue
		}

		pastAvg := pastSum[h] / float64(pastCount[h])
		denominator := tRoom - pastAvg
		if denominator <= 0.5 {
			site.log.DEBUG.Printf("temperature correction: slot %s (h=%02d): hist_avg=%.1f°C too close to room temp=%.1f°C, skipping slot",
				ts.Local().Format("15:04"), h, pastAvg, tRoom)
			continue
		}

		// clamp to prevent extreme corrections from bad data
		factor := min(maxCorrection, max(minCorrection, (tRoom-tFuture)/denominator))
		res[i] = profile[i] * factor
		scaledSlots++

		if logged < 3 && factor != 1.0 && profile[i] > 0 {
			site.log.DEBUG.Printf("temperature correction: slot %s (h=%02d): forecast=%.1f°C, hist_avg=%.1f°C -> scaled factor=%.2fx (load: %.0fWh -> %.0fWh)",
				ts.Local().Format("15:04"), h, tFuture, pastAvg, factor, profile[i]*1e3, res[i]*1e3)
			logged++
		}
	}

	return res
}

// tileAndTrim returns minLen slots of the repeating daily profile, starting at the current 15min slot.
func tileAndTrim(profile []float64, minLen int) []float64 {
	firstSlot := int(time.Now().Truncate(tariff.SlotDuration).Sub(now.BeginningOfDay()) / tariff.SlotDuration)

	res := make([]float64, minLen)
	for i := range res {
		res[i] = profile[(firstSlot+i)%len(profile)]
	}

	return res
}
