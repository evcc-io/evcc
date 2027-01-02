package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util/request"
	optimizer "github.com/evcc-io/optimizer/client"
)

// eosURI is the address of an Akkudoktor EOS server that plans instead of the evcc optimizer
func eosURI() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("EOS_URI")), "/")
}

var (
	eosIdChars = regexp.MustCompile(`[^a-z0-9]+`)

	// last configuration written per path, guarded by the optimizer run lock
	eosConfig = make(map[string]string)
)

// eosDeviceId links a request entry to its EOS device: vehicles by loadpoint, batteries by name
func eosDeviceId(i int, d batteryDetail) string {
	if d.loadpoint != nil {
		return fmt.Sprintf("lp%d", *d.loadpoint+1)
	}
	if id := strings.Trim(eosIdChars.ReplaceAllString(strings.ToLower(d.Name), "_"), "_"); id != "" {
		return id
	}
	return fmt.Sprintf("battery%d", i+1)
}

// eosSeries puts a series that starts now onto the EOS grid that starts at local midnight.
// EOS expects the energy of the whole first slot, scale is the share that is left of it.
func eosSeries(v []float32, before int, scale float64) []float64 {
	res := make([]float64, 0, before+len(v))
	first := float64(v[0]) / scale
	for range before + 1 {
		res = append(res, first)
	}
	for _, f := range v[1:] {
		res = append(res, float64(f))
	}
	return res
}

type eosSolution struct {
	Solution struct {
		Data map[string]map[string]any `json:"data"`
	} `json:"solution"`
}

// eosOptimize translates the optimizer request into EOS configuration and a run,
// and the EOS solution back into the optimizer result
func eosOptimize(client *request.Helper, uri string, req optimizer.OptimizationInput, details requestDetails) (optimizer.OptimizationResult, error) {
	var res optimizer.OptimizationResult

	const slot = int(tariff.SlotDuration / time.Second)
	dt := req.TimeSeries.Dt

	// EOS plans on a fixed grid: use the quarter hour slots, coarse slots at the end stay unplanned
	n := 1
	for n < len(dt) && dt[n] == slot {
		n++
	}
	hours := n * slot / 3600
	if hours == 0 {
		return res, errors.New("eos: horizon too short")
	}

	start := details.Timestamps[0].Add(time.Duration(dt[0]-slot) * time.Second).Local()
	midnight := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
	// shortcut: wrong on the day of a daylight saving change, count the slots in local time then
	before := int(start.Sub(midnight) / tariff.SlotDuration)
	scale := float64(dt[0]) / float64(slot)

	ids := make([]string, len(req.Batteries))
	capacity := make([]float64, len(req.Batteries))
	soc := make(map[string]float64)
	batteries := make(map[string]any)
	inverters := make(map[string]any)
	vehicles := make(map[string]any)
	var directMarketing bool

	for i, b := range req.Batteries {
		d := details.BatteryDetails[i]
		id := eosDeviceId(i, d)
		if slices.Contains(ids, id) {
			return res, fmt.Errorf("eos: duplicate device id %s", id)
		}
		ids[i] = id

		// vehicles without capacity are bounded by their energy limit
		capacity[i] = float64(b.SCapacity)
		if capacity[i] == 0 {
			capacity[i] = d.Capacity * 1e3
		}
		if capacity[i] == 0 {
			capacity[i] = float64(b.SMax)
		}
		if capacity[i] == 0 {
			return res, fmt.Errorf("eos: %s has no capacity", id)
		}

		pct := func(wh float32) float64 {
			return math.Round(min(max(100*float64(wh)/capacity[i], 0), 100))
		}
		soc[id] = min(max(100*float64(b.SInitial)/capacity[i], 0), 100)

		if d.loadpoint != nil {
			// shortcut: EOS has one target and one deadline, so only the last goal is passed on, and fixed
			// demand (p_demand) as the energy to reach by its last slot when there is no goal
			ev := map[string]any{
				"device_id":       id,
				"battery_profile": "generic-ev",
				"profile_adjustment": map[string]any{
					"nominal_capacity_wh": capacity[i],
					"max_charge_power_w":  b.CMax,
				},
				"charge_rates":       []float64{0, math.Round(1e3*float64(b.CMin/b.CMax)) / 1e3, 1},
				"min_soc_percentage": 0,
				"max_soc_percentage": pct(b.SMax),
			}
			target := func(j int, wh float32) {
				ev["min_soc_percentage"] = min(pct(wh), pct(b.SMax))
				ev["min_soc_deadline_datetime"] = details.Timestamps[j].Add(time.Duration(dt[j]) * time.Second).Format(time.RFC3339)
			}

			var demand float32
			for j := range min(n, len(b.PDemand)) {
				if b.PDemand[j] > 0 {
					demand += b.PDemand[j]
					target(j, b.SInitial+demand*etaC(&b))
				}
			}
			for j := min(n, len(b.SGoal)) - 1; j >= 0; j-- {
				if b.SGoal[j] > 0 {
					target(j, b.SGoal[j])
					break
				}
			}
			vehicles[id] = ev
			continue
		}

		directMarketing = directMarketing || b.DischargeToGrid

		batteries[id] = map[string]any{
			"device_id":       id,
			"battery_profile": "generic-lfp",
			"profile_adjustment": map[string]any{
				"nominal_capacity_wh":   capacity[i],
				"max_charge_power_w":    b.CMax,
				"max_discharge_power_w": b.DMax,
			},
			// evcc battery modes carry no power level
			"charge_rates":       []float64{0, 1},
			"grid_export_rates":  []float64{1},
			"min_soc_percentage": pct(b.SMin),
			"max_soc_percentage": pct(b.SMax),
		}

		var acCharge float32
		if b.ChargeFromGrid {
			acCharge = b.CMax
		}
		// EOS needs one inverter per battery, which evcc does not know
		inverters["inv_"+id] = map[string]any{
			"device_id":  "inv_" + id,
			"battery_id": id,
			"profile_adjustment": map[string]any{
				"nominal_power_w":       max(b.CMax, b.DMax),
				"max_ac_charge_power_w": acCharge,
			},
		}
	}

	limit := func(w float32) any {
		if w > 0 {
			return w
		}
		return nil
	}

	config := []struct {
		path  string
		value any
	}{
		{"optimization/interval_sec", slot},
		{"optimization/horizon_hours", hours},
		{"feedintariff/direct_marketing_enabled", directMarketing},
		{"devices/batteries", batteries},
		{"devices/inverters", inverters},
		{"devices/electric_vehicles", vehicles},
		{"devices/grid_connection/import_limit_w", limit(req.Grid.PMaxImp)},
		{"devices/grid_connection/export_limit_w", limit(req.Grid.PMaxExp)},
	}

	// an inverter keeps its battery from being removed
	if body, _ := json.Marshal(batteries); eosConfig["devices/batteries"] != string(body) {
		config = slices.Insert(config, 0, struct {
			path  string
			value any
		}{"devices/inverters", map[string]any{}})
	}

	// shortcut: replaces all EOS devices of a kind including settings made in EOS, write single keys once this is more than a prototype
	for _, c := range config {
		body, err := json.Marshal(c.value)
		if err != nil {
			return res, err
		}
		if eosConfig[c.path] == string(body) {
			continue
		}

		hreq, _ := request.New(http.MethodPut, uri+"/v1/config/"+c.path, strings.NewReader(string(body)), request.JSONEncoding)
		if _, err := client.DoBody(hreq); err != nil {
			return res, fmt.Errorf("eos: config %s: %w", c.path, err)
		}
		eosConfig[c.path] = string(body)
	}

	ts := req.TimeSeries
	run := map[string]any{
		"soc": soc,
		"forecasts": map[string]any{
			"pv_forecast_wh":           eosSeries(ts.Ft[:n], before, scale),
			"total_load":               eosSeries(ts.Gt[:n], before, scale),
			"electricity_price_per_wh": eosSeries(ts.PN[:n], before, 1),
			"feed_in_tariff_per_wh":    eosSeries(ts.PE[:n], before, 1),
		},
	}

	hreq, _ := request.New(http.MethodPost, uri+"/v1/energy-management/run", request.MarshalJSON(run), request.JSONEncoding)
	if _, err := client.DoBody(hreq); err != nil {
		return res, fmt.Errorf("eos: run: %w", err)
	}

	var sol eosSolution
	if err := client.GetJSON(uri+"/v1/energy-management/optimization/solution", &sol); err != nil {
		return res, fmt.Errorf("eos: solution: %w", err)
	}

	// rows by time, starting with the running slot
	keys := make([]time.Time, 0, len(sol.Solution.Data))
	rows := make(map[time.Time]map[string]any)
	for k, row := range sol.Solution.Data {
		t, err := time.Parse(time.RFC3339, k)
		if err != nil {
			return res, fmt.Errorf("eos: solution: %w", err)
		}
		keys = append(keys, t)
		rows[t] = row
	}
	slices.SortFunc(keys, time.Time.Compare)

	if len(keys) == 0 || !keys[0].Equal(start) {
		return res, fmt.Errorf("eos: solution does not start at %v", start)
	}

	value := func(slot int, col string) float32 {
		v, _ := rows[keys[slot]][col].(float64)
		return float32(v)
	}
	series := func(col string) []float32 {
		res := make([]float32, len(dt))
		for i := range min(len(keys), len(dt)) {
			res[i] = value(i, col)
		}
		return res
	}

	res.Status = optimizer.Optimal
	res.GridImport = series("grid_consumption_energy_wh")
	res.GridExport = series("grid_feedin_energy_wh")

	for i, id := range ids {
		bat := optimizer.BatteryResult{
			ChargingPower:    make([]float32, len(dt)),
			DischargingPower: make([]float32, len(dt)),
			StateOfCharge:    make([]float32, len(dt)),
		}

		// EOS gives the state of charge at the start of a slot, the optimizer at its end
		soc := func(slot int) float32 {
			return value(min(slot, len(keys)-1), id+"_soc_factor") * float32(capacity[i])
		}

		for j := range dt {
			bat.StateOfCharge[j] = soc(j + 1)
			if j >= len(keys) {
				continue
			}

			if details.BatteryDetails[i].loadpoint != nil {
				bat.ChargingPower[j] = value(j, id+"_energy_wh")
				continue
			}

			// shortcut: energy in the battery, without the conversion losses EOS accounts for
			if delta := soc(j+1) - soc(j); delta > 0 {
				bat.ChargingPower[j] = delta
			} else {
				bat.DischargingPower[j] = -delta
			}
		}

		res.Batteries = append(res.Batteries, bat)
	}

	return res, nil
}
