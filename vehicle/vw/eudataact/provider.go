package eudataact

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
)

const (
	// portalLatency is the margin added to a dataset's timestamp before the
	// following dataset is expected to be available for download
	portalLatency = time.Minute
	// errorGrace is how long the last data is served while updates keep failing
	errorGrace = time.Hour

	kmPerMile = 1.609344
)

// Provider implements the vehicle api on top of the EU Data Act dataset.
//
// The portal is not a live api: it stores a new dataset roughly every
// portalInterval and only ever appends. Rather than re-reading the full history
// on every poll, a store downloads each dataset once and merges its data points
// into a single map, keeping the newest value per field across all datasets. The
// status getter is cached; instead of relying on the cache ttl alone, each read
// schedules a reset for the moment the next dataset is expected (the dataset's
// timestamp plus portalInterval and a latency margin), so the map is updated as
// soon as the portal delivers a new dataset.
type Provider struct {
	statusG   func() ([]point, error)
	socKeys   []string
	limitKeys []string
}

// NewProvider creates a vehicle api provider
// socKeys are soc field keys or names tried before the default ones.
// limitKeys are target soc field keys that replace the name based lookup if present.
func NewProvider(log *util.Logger, client *API, vin string, cache time.Duration, socKeys, limitKeys []string) *Provider {
	v := &Provider{socKeys: socKeys, limitKeys: limitKeys}
	s := sharedStore(client)

	var (
		cached util.Cacheable[[]point]
		lastOK time.Time
	)
	cached = util.ResettableCached(func() ([]point, error) {
		ts, err := s.update(vin)
		if err == nil {
			lastOK = time.Now()
			if !ts.IsZero() {
				time.AfterFunc(resetDelay(ts, cache), cached.Reset)
			}
			return s.snapshot(vin), nil
		}

		// the data is outdated while catching up, the loadpoint must read again
		if errors.Is(err, api.ErrMustRetry) {
			return nil, err
		}

		// serve the last data over transient portal errors, surface persistent ones
		if data := s.snapshot(vin); keepData(data, lastOK) {
			log.ERROR.Println(err)
			return data, nil
		}

		return nil, err
	}, cache)

	v.statusG = cached.Get

	return v
}

// keepData reports whether data may still be served after a failed update
func keepData(data []point, lastOK time.Time) bool {
	return len(data) > 0 && time.Since(lastOK) < errorGrace
}

// resetDelay returns the delay until the dataset following the one delivered at
// ts is expected to be available. It never returns less than portalLatency so a
// late or repeated dataset does not cause immediate re-polling.
func resetDelay(ts time.Time, cache time.Duration) time.Duration {
	if d := time.Until(ts.Add(cache + portalLatency)); d > portalLatency {
		return d
	}
	return portalLatency
}

// lookup returns the freshest present value among the given field names (most to
// least authoritative); the highest Seq wins, equal Seq keeps the priority order.
func lookup(data []point, fields ...string) *point {
	var best *point
	for _, f := range fields {
		if p := find(data, f); p != nil && (best == nil || p.Seq > best.Seq) {
			best = p
		}
	}
	return best
}

var _ api.Battery = (*Provider)(nil)

// Soc implements the api.Battery interface
func (v *Provider) Soc() (float64, error) {
	data, err := v.statusG()
	if err != nil {
		return 0, err
	}

	keys := append(slices.Clone(v.socKeys), KeyBatteryStateReportSoc, FieldHvBatteryLevelValue, FieldHvBatteryLevelNested, FieldSoc, KeyEnyaqSoc)
	if p := lookup(data, keys...); p != nil {
		return strconv.ParseFloat(p.Value, 64)
	}

	if soc, ok := energySoc(data); ok {
		return soc, nil
	}

	return 0, api.ErrNotAvailable
}

// energySoc derives the soc from the battery energy content if no soc field is delivered
func energySoc(data []point) (float64, bool) {
	cur, maxE := find(data, FieldEnergyCurrent), find(data, FieldEnergyMaximal)
	if cur == nil || maxE == nil {
		return 0, false
	}

	c, err1 := strconv.ParseFloat(cur.Value, 64)
	m, err2 := strconv.ParseFloat(maxE.Value, 64)
	if err1 != nil || err2 != nil || m <= 0 || c < 0 || c > m {
		return 0, false
	}

	return c / m * 100, true
}

var _ api.VehicleRange = (*Provider)(nil)

// Range implements the api.VehicleRange interface
func (v *Provider) Range() (int64, error) {
	data, err := v.statusG()
	if err != nil {
		return 0, err
	}

	if p := lookup(data, FieldRangeSecondary, FieldRangePrimary, FieldRangeCombined, KeyRangeID3); p != nil {
		f, err := strconv.ParseFloat(p.Value, 64)
		return int64(f), err
	}

	if rng, ok := cruisingRange(data); ok {
		return int64(rng), nil
	}

	return 0, api.ErrNotAvailable
}

// newest returns the point with the given field name and the highest Seq
func newest(data []point, name string) *point {
	var best *point
	for i, p := range data {
		if p.Name == name && (best == nil || p.Seq > best.Seq) {
			best = &data[i]
		}
	}
	return best
}

// cruisingRange returns the freshest electric range in km from the indexed
// battery_state_report.cruising_ranges entries (Cupra Born)
func cruisingRange(data []point) (float64, bool) {
	var (
		res float64
		seq uint64
		ok  bool
	)

	for _, p := range data {
		idx, found := strings.CutPrefix(p.Name, FieldCruisingRanges)
		if !found {
			continue
		}
		if idx, found = strings.CutSuffix(idx, "].range"); !found {
			continue
		}

		r := newest(data, p.Name)
		if ok && r.Seq <= seq {
			continue
		}

		if e := newest(data, FieldCruisingRanges+idx+"].engine_type"); e == nil || e.Value != EngineTypeElectric {
			continue
		}

		f, err := strconv.ParseFloat(r.Value, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			continue
		}

		if u := newest(data, FieldCruisingRanges+idx+"].unit"); u != nil && strings.Contains(strings.ToUpper(u.Value), "MILE") {
			f *= kmPerMile
		}

		res, seq, ok = f, r.Seq, true
	}

	return res, ok
}

var _ api.VehicleOdometer = (*Provider)(nil)

// Odometer implements the api.VehicleOdometer interface
func (v *Provider) Odometer() (float64, error) {
	data, err := v.statusG()
	if err != nil {
		return 0, err
	}

	if p := lookup(data, KeyMileageValue, FieldOdometer, FieldOdometerValue); p != nil {
		return strconv.ParseFloat(p.Value, 64)
	}

	return 0, api.ErrNotAvailable
}

var _ api.ChargeState = (*Provider)(nil)

// Status implements the api.ChargeState interface
func (v *Provider) Status() (api.ChargeStatus, error) {
	status := api.StatusA // disconnected

	data, err := v.statusG()
	if err != nil {
		return status, err
	}

	// block 1: explicit plug state
	if p := lookup(data, FieldPlugState, FieldChargingPlug1ConnectionState); p != nil && strings.EqualFold(p.Value, "connected") {
		status = api.StatusB
	}

	// block 2: flat charging_state field and the current_charge_state field
	if p := lookup(data, FieldChargingState, FieldCurrentChargeState); p != nil &&
		(strings.Contains(strings.ToUpper(p.Value), "CHARGING_HV") ||
			strings.EqualFold(p.Value, "charging") ||
			strings.EqualFold(p.Value, "conservationCharging") ||
			strings.EqualFold(p.Value, "CHARGE_STATE_CONSERVATION_CHARGING")) {
		status = api.StatusC
	}

	// block 3: charging_scenario is the most explicit plug/charge signal
	if p := lookup(data, FieldChargingScenario); p != nil && status != api.StatusC {
		upper := strings.ToUpper(p.Value)
		switch {
		case strings.HasSuffix(upper, "_ACTIVE"):
			status = api.StatusC
		// the car reports finished if it's plugged in but not charging
		case strings.HasSuffix(upper, "_FINISHED"):
			status = api.StatusB
		}
	}

	return status, nil
}

var _ api.SocLimiter = (*Provider)(nil)

// GetLimitSoc implements the api.SocLimiter interface
func (v *Provider) GetLimitSoc() (int64, error) {
	data, err := v.statusG()
	if err != nil {
		return 0, err
	}

	// the battery care mode threshold only reflects the target soc while care
	// mode is active; otherwise it is unrelated and must not be used (see #32520)
	fields := []string{FieldTargetSoc}

	// some cars report settings.target_soc under several keys, only one follows the app
	if slices.ContainsFunc(data, func(p point) bool { return slices.Contains(v.limitKeys, p.Key) }) {
		fields = slices.Clone(v.limitKeys)
	}
	if p := find(data, FieldBcamActivation); p != nil && p.Value == BcamActivationActivated {
		fields = append(fields, FieldChargeBcamThreshold)
	}

	if p := lookup(data, fields...); p != nil {
		f, err := strconv.ParseFloat(p.Value, 64)
		return int64(f), err
	}

	return 0, api.ErrNotAvailable
}
