package core

import (
	"math"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util/config"
	optimizer "github.com/evcc-io/optimizer/client"
)

// equalPriceTolerance treats import prices as equal within this relative difference
const equalPriceTolerance = 1e-3

// gridChargeWindow returns the grid charge power (W) that spreads the battery's planned grid
// charging evenly over the window of equal import price starting at the active slot.
//
// The optimization is linear: with several slots at the same price it is indifferent between
// charging one slot at full power or all of them gently and typically picks an extreme.
// Spreading the window's energy gives the same cost with the lowest charge power. A short cheap
// window (e.g. a single 15 min slot of a dynamic tariff) still charges at the planned power.
//
// gridShare returns the part of a slot's planned charge energy (Wh) that comes from the grid.
// The window ends at the first slot with a different price or with planned discharge.
// With an import limit the power is capped at the active slot's import headroom, reported by limited.
func gridChargeWindow(res optimizer.BatteryResult, ts optimizer.TimeSeries, grid optimizer.GridConfig, gridImport []float32, slot int, gridShare func(i int) float64) (power float64, limited bool) {
	if slot < 0 || slot >= len(ts.PN) || slot >= len(ts.Dt) || slot >= len(res.ChargingPower) {
		return 0, false
	}

	price := float64(ts.PN[slot])
	var energy, hours float64

	for i := slot; i < min(len(ts.PN), len(ts.Dt), len(res.ChargingPower), len(res.DischargingPower)); i++ {
		if math.Abs(float64(ts.PN[i])-price) > equalPriceTolerance*math.Abs(price) {
			break
		}

		slotHours := float64(ts.Dt[i]) / 3600
		if slotHours <= 0 {
			break
		}

		if i > slot && float64(res.DischargingPower[i])/slotHours > suggestionThreshold {
			break
		}

		energy += gridShare(i)
		hours += slotHours
	}

	if hours <= 0 || energy <= 0 {
		return 0, false
	}

	power = energy / hours

	// stay within the import headroom the plan leaves in the active slot
	if grid.PMaxImp > 0 && slot < len(gridImport) {
		if slotHours := float64(ts.Dt[slot]) / 3600; slotHours > 0 {
			headroom := max(float64(grid.PMaxImp)-float64(gridImport[slot])/slotHours+gridShare(slot)/slotHours, 0)
			if headroom < power {
				return headroom, true
			}
		}
	}

	return power, false
}

// batteryChargeRate converts a grid charge power into the device's charge rate in percent of
// its max charge power. It rounds up to whole percent so the plan's energy is reached, but down
// when the power is limited by the import headroom. It returns false if the rate cannot be determined.
func batteryChargeRate(power, maxChargePower, maxRate float64, limited bool) (float64, bool) {
	if power <= 0 || maxChargePower <= 0 {
		return 0, false
	}

	round := math.Ceil
	if limited {
		round = math.Floor
	}
	rate := round(100 * power / maxChargePower)

	return min(max(rate, 1), maxRate), true
}

// applyBatteryChargeRate writes the charge rate of a battery in charge mode. The rate follows
// the optimizer's grid charge power and is only written when it changes or the mode was just
// set, since setting the charge mode resets the device to its configured max rate.
func (site *Site) applyBatteryChargeRate(dev config.Device[api.Meter], mode api.BatteryMode, modeWritten bool) error {
	name := dev.Config().Name

	if site.batteryRateApplied == nil {
		site.batteryRateApplied = make(map[string]float64)
	}

	if mode != api.BatteryCharge {
		delete(site.batteryRateApplied, name)
		return nil
	}

	meter := dev.Instance()

	ctrl, ok := api.Cap[api.BatteryChargeRateController](meter)
	if !ok {
		return nil
	}

	maxRate := ctrl.MaxChargeRate()
	rate := maxRate

	// the optimizer's grid charge power, otherwise the device's max rate
	if s := site.suggestion(batteryKey(name), api.BatteryCharge.String()); site.Automatic() && s != nil && s.GridCharge > 0 {
		if lim, ok := api.Cap[api.BatteryPowerLimiter](meter); ok {
			if maxCharge, _, err := lim.GetPowerLimits(); err == nil {
				if r, ok := batteryChargeRate(s.GridCharge, maxCharge, maxRate, s.GridChargeLimited); ok {
					rate = r
				}
			}
		}
	}

	// setting the charge mode already wrote the max rate
	if modeWritten && rate == maxRate {
		site.batteryRateApplied[name] = rate
		return nil
	}

	if applied, ok := site.batteryRateApplied[name]; ok && applied == rate && !modeWritten {
		return nil
	}

	if err := ctrl.SetBatteryChargeRate(rate); err != nil {
		return err
	}

	site.batteryRateApplied[name] = rate
	site.log.DEBUG.Printf("set battery %s charge rate: %.0f%%", deviceTitleOrName(dev), rate)

	return nil
}
