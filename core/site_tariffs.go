package core

import (
	"encoding/json"
	"math"
	"slices"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/metrics"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	"github.com/jinzhu/now"
	"github.com/samber/lo"
)

// forecastSeries and solarDetails implement BytesMarshaler so MQTT publishes one
// json message per forecast key instead of decomposing every slot into its own
// topic (several thousand messages per update).
type forecastSeries [][]float64

var _ api.BytesMarshaler = (*forecastSeries)(nil)

func (s forecastSeries) MarshalBytes() ([]byte, error) {
	return json.Marshal(s)
}

// forecast is published as one shard per field. The series stay unchanged between
// updates, the solar details change every cycle and are kept small.
type forecast struct {
	Co2          forecastSeries `json:"co2,omitempty"`
	FeedIn       forecastSeries `json:"feedin,omitempty"`
	Grid         forecastSeries `json:"grid,omitempty"`
	Planner      forecastSeries `json:"planner,omitempty"`
	Solar        timeseries     `json:"solar,omitempty"`
	SolarDetails *solarDetails  `json:"solarDetails,omitempty"`
	Temperature  forecastSeries `json:"temperature,omitempty"`
}

type solarDetails struct {
	Scale float64        `json:"scale"`          // trailing percentile solar scale factor, 1 if unscaled
	Days  []dailyDetails `json:"days,omitempty"` // energy per day, starting today, adjusted if enabled
}

var _ api.BytesMarshaler = (*solarDetails)(nil)

func (d solarDetails) MarshalBytes() ([]byte, error) {
	return json.Marshal(d)
}

type dailyDetails struct {
	Timestamp int64   `json:"ts"`       // start of day, unix seconds
	Energy    float64 `json:"energy"`   // Wh, today from now on
	Complete  bool    `json:"complete"` // forecast reaches the end of the day
}

// forecastRates publishes rates as [start, end, value] with the timestamps in
// unix seconds. The forecast is the largest payload evcc sends and RFC3339
// timestamps are two thirds of it. Estimates carry a trailing 1.
func forecastRates(rr api.Rates) forecastSeries {
	// keep nil for empty rates: shards are published without omitempty
	if len(rr) == 0 {
		return nil
	}

	return lo.Map(rr, func(r api.Rate, _ int) []float64 {
		res := []float64{float64(r.Start.Unix()), float64(r.End.Unix()), r.Value}
		if r.Estimate {
			res = append(res, 1)
		}
		return res
	})
}

// coveredShare returns the part of the consumption between powerFrom and powerTo that the
// available power covers. The consumption below powerFrom gets the available power first.
func coveredShare(available, powerFrom, powerTo float64) float64 {
	available = math.Max(0, available-powerFrom)

	power := powerTo - powerFrom
	share := math.Min(available, power) / power

	if math.IsNaN(share) {
		if available > 0 {
			share = 1
		} else {
			share = 0
		}
	}

	return share
}

// sourceShares returns the share of the consumption between powerFrom and powerTo that PV covers
// and the share the battery covers. PV comes before the battery, as in the energy attribution.
func (site *Site) sourceShares(powerFrom float64, powerTo float64) (pv, battery float64) {
	state := site.state()
	pvPower := math.Max(0, state.pvPower)

	pv = coveredShare(pvPower, powerFrom, powerTo)
	covered := coveredShare(pvPower+math.Max(0, state.battery.Power), powerFrom, powerTo)

	return pv, covered - pv
}

// autarky returns the share of a consumption covered by PV, directly or via the battery.
// stock is the PV share of the stored energy, an unknown stock counts as PV.
func autarky(pv, battery float64, stock *float64) float64 {
	if stock == nil {
		return pv + battery
	}
	return pv + battery**stock
}

// effectivePrice calculates the real energy price based on self-produced and grid-imported energy.
// Battery energy costs the price of the stored energy, or the feed-in price like PV while that is unknown.
func (site *Site) effectivePrice(pvShare, batteryShare float64, battery *float64) *float64 {
	grid, err := tariff.Now(site.GetTariff(api.TariffUsageGrid))
	if err != nil {
		return nil
	}

	feedin, err := tariff.Now(site.GetTariff(api.TariffUsageFeedIn))
	if err != nil {
		feedin = 0
	}

	batteryPrice := feedin
	if battery != nil {
		batteryPrice = *battery
	}

	effPrice := grid*(1-pvShare-batteryShare) + feedin*pvShare + batteryPrice*batteryShare
	return &effPrice
}

// effectiveCo2 calculates the amount of emitted co2 based on self-produced and grid-imported energy.
// Battery energy carries the CO2 of the stored energy, or none like PV while that is unknown.
func (site *Site) effectiveCo2(pvShare, batteryShare float64, battery *float64) *float64 {
	co2, err := tariff.Now(site.GetTariff(api.TariffUsageCo2))
	if err != nil {
		return nil
	}

	effCo2 := co2 * (1 - pvShare - batteryShare)
	if battery != nil {
		effCo2 += *battery * batteryShare
	}
	return &effCo2
}

func (site *Site) publishTariffs(pvShareHome, batteryShareHome, pvShareLoadpoints, batteryShareLoadpoints float64) {
	battery := site.state().battery
	site.publish(keys.AutarkyHome, autarky(pvShareHome, batteryShareHome, battery.PvShare))
	site.publish(keys.AutarkyLoadpoints, autarky(pvShareLoadpoints, batteryShareLoadpoints, battery.PvShare))

	if v, err := tariff.Now(site.GetTariff(api.TariffUsageGrid)); err == nil {
		site.publish(keys.TariffGrid, v)
	}
	if v, err := tariff.Now(site.GetTariff(api.TariffUsageFeedIn)); err == nil {
		site.publish(keys.TariffFeedIn, v)
	}
	if v, err := tariff.Now(site.GetTariff(api.TariffUsageCo2)); err == nil {
		site.publish(keys.TariffCo2, v)
	}
	if v, err := tariff.Now(site.GetTariff(api.TariffUsageSolar)); err == nil {
		site.publish(keys.TariffSolar, v)
	}
	if v, err := tariff.Now(site.GetTariff(api.TariffUsageTemperature)); err == nil {
		site.publish(keys.TariffTemperature, v)
	}
	if v := site.effectivePrice(pvShareHome, batteryShareHome, battery.Price); v != nil {
		site.publish(keys.TariffPriceHome, v)
	}
	if v := site.effectiveCo2(pvShareHome, batteryShareHome, battery.Co2); v != nil {
		site.publish(keys.TariffCo2Home, v)
	}
	if v := site.effectivePrice(pvShareLoadpoints, batteryShareLoadpoints, battery.Price); v != nil {
		site.publish(keys.TariffPriceLoadpoints, v)
	}
	if v := site.effectiveCo2(pvShareLoadpoints, batteryShareLoadpoints, battery.Co2); v != nil {
		site.publish(keys.TariffCo2Loadpoints, v)
	}

	if solar := tariff.Rates(site.GetTariff(api.TariffUsageSolar)); len(solar) > 0 {
		site.collectSolarForecast(solar)
	}

	site.publishForecast()
	site.persistTariffs()
}

func (site *Site) publishForecast() {
	// the update loop must not overwrite a toggled adjustment with a stale forecast
	site.forecastMu.Lock()
	defer site.forecastMu.Unlock()

	fc := forecast{
		Co2:         forecastRates(tariff.Rates(site.GetTariff(api.TariffUsageCo2))),
		FeedIn:      forecastRates(tariff.Rates(site.GetTariff(api.TariffUsageFeedIn))),
		Planner:     forecastRates(tariff.Rates(site.GetTariff(api.TariffUsagePlanner))),
		Grid:        forecastRates(tariff.Rates(site.GetTariff(api.TariffUsageGrid))),
		Temperature: forecastRates(tariff.Rates(site.GetTariff(api.TariffUsageTemperature))),
	}

	if solar := tariff.Rates(site.GetTariff(api.TariffUsageSolar)); len(solar) > 0 {
		adjusted := scaleSolar(solar, site.effectiveSolarScale())
		fc.Solar = solarTimeseries(adjusted)
		fc.SolarDetails = &solarDetails{
			Scale: site.solarScale(),
			Days:  solarDays(adjusted, time.Now()),
		}
	}

	site.publish(keys.Forecast, util.NewSharder(keys.Forecast, fc))
}

// persistTariffs stores tariff values once per 15min boundary. Like the meter
// collectors it is driven by the update loop, skipping the partial boot slot.
func (site *Site) persistTariffs() {
	slot := time.Now().Truncate(tariff.SlotDuration)

	last := site.tariffSlot
	site.tariffSlot = slot

	// skip repeat ticks within the slot and the partial boot slot
	if last.IsZero() || !slot.After(last) {
		return
	}

	value := func(u api.TariffUsage) *float64 {
		if r, err := tariff.At(site.GetTariff(u), slot); err == nil {
			return &r.Value
		}
		return nil
	}

	if err := metrics.PersistTariffs(slot,
		value(api.TariffUsageGrid),
		value(api.TariffUsageFeedIn),
		value(api.TariffUsageCo2),
		value(api.TariffUsageTemperature),
	); err != nil {
		site.log.ERROR.Printf("persist tariffs: %v", err)
	}
}

// forecastSlotEnergy is the energy expected in the slot covering now, integrated
// the same way as the published forecast so the persisted history matches the
// curve the UI draws. Beyond the forecast horizon it is zero.
func forecastSlotEnergy(solar api.Rates, now time.Time) float64 {
	slot := now.Truncate(tariff.SlotDuration)
	return solarEnergy(solar, slot, slot.Add(tariff.SlotDuration)) / 1e3
}

// forecastChanged reports whether solar differs from the saved forecast. Slots that
// expired since are not a change, the tariff drops them on every read.
func forecastChanged(saved, solar api.Rates) bool {
	if len(solar) > 0 {
		i, _ := slices.BinarySearchFunc(saved, solar[0].Start, func(r api.Rate, ts time.Time) int {
			return r.Start.Compare(ts)
		})
		saved = saved[i:]
	}

	return !slices.EqualFunc(solar, saved, func(a, b api.Rate) bool {
		return a.Start.Equal(b.Start) && a.Value == b.Value
	})
}

// parseForecast reads a snapshot in the [[ts, W], ...] notation of timeseries.MarshalJSON
func parseForecast(s string) (api.Rates, error) {
	res := api.Rates{}
	if s == "" {
		return res, nil
	}

	var ts [][2]float64
	if err := json.Unmarshal([]byte(s), &ts); err != nil {
		return res, err
	}

	for _, e := range ts {
		res = append(res, api.Rate{Start: time.Unix(int64(e[0]), 0), Value: e[1]})
	}

	return res, nil
}

// persistForecast snapshots the solar forecast, serializing it only when the rates changed
func (site *Site) persistForecast(solar api.Rates) {
	// continue from the latest snapshot after a restart, non-nil once loaded
	if site.solarSaved == nil {
		s, err := site.collectors[metrics.Forecast].LatestForecast()
		if err == nil {
			site.solarSaved, err = parseForecast(s)
		}
		if err != nil {
			site.log.ERROR.Printf("latest forecast: %v", err)
			site.solarSaved = api.Rates{}
		}
	}

	if !forecastChanged(site.solarSaved, solar) {
		return
	}

	b, err := timeseries(solarTimeseries(solar)).MarshalJSON()
	if err != nil {
		site.log.ERROR.Printf("persist forecast: %v", err)
		return
	}

	// a change within the slot of the last snapshot is retried until the next slot
	if saved, err := site.collectors[metrics.Forecast].PersistForecast(b); err != nil {
		site.log.ERROR.Printf("persist forecast: %v", err)
	} else if saved {
		site.solarSaved = solar
	}
}

// maxSolarDays bounds the day list against far-future forecast timestamps
const maxSolarDays = 100

// solarDays returns the forecast energy of each day from today until the forecast ends
func solarDays(solar api.Rates, ts time.Time) []dailyDetails {
	if len(solar) == 0 {
		return nil
	}

	end := solar[len(solar)-1].End

	var res []dailyDetails
	for bod := now.With(ts).BeginningOfDay(); bod.Before(end) && len(res) < maxSolarDays; bod = bod.AddDate(0, 0, 1) {
		eod := bod.AddDate(0, 0, 1)

		// past slots are not available, today counts from now
		from := bod
		if len(res) == 0 {
			from = ts
		}

		res = append(res, dailyDetails{
			Timestamp: bod.Unix(),
			Energy:    solarEnergy(solar, from, eod),
			Complete:  !end.Before(eod),
		})
	}

	return res
}

// collectSolarForecast records the raw forecast of the current slot, which the solar scale is based on
func (site *Site) collectSolarForecast(solar api.Rates) {
	if err := site.collectors[metrics.Forecast].SetEnergy(forecastSlotEnergy(solar, time.Now())); err != nil {
		site.log.ERROR.Printf("solar forecast collector: %v", err)
	}

	site.persistForecast(solar)

	if r, err := tariff.At(site.GetTariff(api.TariffUsageTemperature), time.Now()); err == nil {
		if err := site.collectors[metrics.Temperature].SetSocTemp(r.Value, true); err != nil {
			site.log.ERROR.Printf("temperature collector soc_temp: %v", err)
		}
	}
}

func scaleSolar(solar api.Rates, scale float64) api.Rates {
	return lo.Map(solar, func(r api.Rate, _ int) api.Rate {
		r.Value *= scale
		return r
	})
}

// effectiveSolarScale returns the scale used to adjust the published solar forecast
// and the optimizer's solar input if forecast adjustment is enabled, 1 otherwise.
func (site *Site) effectiveSolarScale() float64 {
	if !site.GetSolarAdjusted() {
		return 1
	}
	return site.solarScale()
}

const (
	solarScaleWindow     = 30  // trailing window of days to consider
	solarScaleMinSamples = 14  // minimum daily ratios before applying a scale
	solarScalePercentile = 0.5 // percentile of the daily ratio distribution to use
	solarScaleMinEnergy  = 0.5 // kWh, skip days where either side is too small for a meaningful ratio
)

// solarScale computes a scale factor for the solar forecast by sorting the daily
// produced/forecasted solar ratio over a trailing window of completed days and
// picking the value at a configured percentile (window: solarScaleWindow,
// percentile: solarScalePercentile). This captures the installation's systematic
// bias (soiling, shading, model error) instead of a single day's weather noise.
// The current (partial) day is excluded; returns 1 when there is not enough history.
//
// Depends only on completed days, so it's cached instead of recomputed per run.
//
// The result only depends on completed days, so it cannot change within a day. It is
// cached accordingly instead of being recomputed on every optimizer run.
func (site *Site) solarScale() float64 {
	scale, err := site.solarScaleCached()
	if err != nil {
		return 1
	}
	return scale
}

// querySolarScale does the actual metrics query and percentile calculation
// for solarScale, given the current beginning-of-day boundary.
func (site *Site) querySolarScale(bod time.Time) (float64, error) {
	from := bod.AddDate(0, 0, -solarScaleWindow)
	series, err := metrics.QueryEnergy(from, time.Now(), "day", true)
	if err != nil {
		return 0, err
	}

	pv := make(map[string]float64, solarScaleWindow)
	fcst := make(map[string]float64, solarScaleWindow)
	for _, s := range series {
		var m map[string]float64
		switch s.Group {
		case metrics.PV:
			m = pv
		case metrics.Forecast:
			m = fcst
		default:
			continue
		}
		for _, d := range s.Data {
			m[d.Start.Format("2006-01-02")] = d.Energy
		}
	}

	today := bod.Format("2006-01-02")
	ratios := make([]float64, 0, len(fcst))
	for day, f := range fcst {
		// skip today (partial) and dark days where the ratio is noise. The threshold
		// applies to production as well: a near-zero yield against a healthy forecast
		// is a fault (snow, soiling, inverter or metering outage), not a bias that
		// should be projected onto the next solarScaleWindow days.
		if p := pv[day]; day != today && f > solarScaleMinEnergy && p > solarScaleMinEnergy {
			ratios = append(ratios, p/f)
		}
	}

	scale, ok := percentileOf(ratios, solarScalePercentile, solarScaleMinSamples)
	if !ok {
		return 1, nil
	}
	site.log.DEBUG.Printf("solar scale P%.0f over %d days = %.3f", solarScalePercentile*100, len(ratios), scale)
	return scale, nil
}

// percentileOf returns the p-th percentile (0..1) of values by nearest-rank on the
// sorted series, or false when fewer than minSamples are present.
func percentileOf(values []float64, p float64, minSamples int) (float64, bool) {
	if len(values) < minSamples {
		return 0, false
	}
	s := slices.Clone(values)
	slices.Sort(s)
	return s[int(p*float64(len(s)-1))], true
}

func (site *Site) isDynamicTariff(usage api.TariffUsage) bool {
	tariff := site.GetTariff(usage)
	return tariff != nil && tariff.Type() != api.TariffTypePriceStatic
}
