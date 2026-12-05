package core

import (
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/core/site"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/grid"
	"github.com/samber/lo"
)

var _ site.API = (*Site)(nil)

var (
	ErrBatteryNotConfigured             = errors.New("battery not configured")
	ErrBatteryControlNotAvailable       = errors.New("battery control not available")
	ErrBatteryGridDischargeNotAvailable = errors.New("battery grid discharge not available")

	// ErrOptimizerAutomatic marks settings the optimizer decides on its own
	ErrOptimizerAutomatic = errors.New("not available in automatic mode")
)

// filterConfigurableDevices filters references to configurable devices of the given handler
func filterConfigurableDevices[T any](h config.Handler[T], ref []string) []string {
	return lo.Filter(ref, func(ref string, _ int) bool {
		dev, _ := h.ByName(ref)
		_, ok := dev.(config.ConfigurableDevice[T])
		return ok
	})
}

// filterConfigurableMeter filters configurable meters
func filterConfigurableMeter(ref []string) []string {
	return filterConfigurableDevices(config.Meters(), ref)
}

// filterConfigurableCurtailers filters configurable curtailment devices
func filterConfigurableCurtailers(ref []string) []string {
	return filterConfigurableDevices(config.Curtailers(), ref)
}

// Optimize updates the optimizer
func (site *Site) Optimize() {
	site.optimizerTrigger(true)
}

// GetTitle returns the title
func (site *Site) GetTitle() string {
	site.RLock()
	defer site.RUnlock()
	return site.Title
}

// SetTitle sets the title
func (site *Site) SetTitle(title string) {
	site.Lock()
	defer site.Unlock()

	site.Title = title
	site.publish(keys.SiteTitle, title)
	settings.SetString(keys.Title, title)
}

// GetCountry returns the ISO 3166-1 alpha-2 country code
func (site *Site) GetCountry() string {
	country, _ := settings.String(keys.Country)
	return country
}

// SetCountry sets the ISO 3166-1 alpha-2 country code
func (site *Site) SetCountry(country string) {
	settings.SetString(keys.Country, country)
	site.publish(keys.Country, country)
}

// GetGridConnection returns the grid connection, 3p4w (with neutral, default) or 3p3w (without neutral)
func (site *Site) GetGridConnection() string {
	if v, _ := settings.String(keys.GridConnection); v == grid.Connection3P3W {
		return v
	}
	return grid.Connection3P4W
}

// SetGridConnection sets the grid connection and applies it to the current to power conversion
func (site *Site) SetGridConnection(conn string) {
	site.Lock()
	defer site.Unlock()

	settings.SetString(keys.GridConnection, conn)
	grid.SetNoNeutral(conn == grid.Connection3P3W)
	site.publish(keys.GridConnection, conn)
}

// GetGridMeterRef returns the GridMeterRef
func (site *Site) GetGridMeterRef() string {
	site.RLock()
	defer site.RUnlock()
	return site.Meters.GridMeterRef
}

// SetGridMeterRef sets the GridMeterRef
func (site *Site) SetGridMeterRef(ref string) {
	site.Lock()
	defer site.Unlock()

	site.Meters.GridMeterRef = ref
	settings.SetString(keys.GridMeter, ref)
}

// GetPVMeterRefs returns the PvMeterRef
func (site *Site) GetPVMeterRefs() []string {
	site.RLock()
	defer site.RUnlock()
	return site.Meters.PVMetersRef
}

// SetPVMeterRefs sets the PvMeterRef
func (site *Site) SetPVMeterRefs(ref []string) {
	site.Lock()
	defer site.Unlock()

	site.Meters.PVMetersRef = ref
	settings.SetString(keys.PvMeters, strings.Join(filterConfigurableMeter(ref), ","))
}

// GetBatteryMeterRefs returns the BatteryMeterRef
func (site *Site) GetBatteryMeterRefs() []string {
	site.RLock()
	defer site.RUnlock()
	return site.Meters.BatteryMetersRef
}

// SetBatteryMeterRefs sets the BatteryMeterRef
func (site *Site) SetBatteryMeterRefs(ref []string) {
	site.Lock()
	defer site.Unlock()

	site.Meters.BatteryMetersRef = ref
	settings.SetString(keys.BatteryMeters, strings.Join(filterConfigurableMeter(ref), ","))
}

// GetAuxMeterRefs returns the AuxMeterRef
func (site *Site) GetAuxMeterRefs() []string {
	site.RLock()
	defer site.RUnlock()
	return site.Meters.AuxMetersRef
}

// SetAuxMeterRefs sets the AuxMeterRef
func (site *Site) SetAuxMeterRefs(ref []string) {
	site.Lock()
	defer site.Unlock()

	site.Meters.AuxMetersRef = ref
	settings.SetString(keys.AuxMeters, strings.Join(filterConfigurableMeter(ref), ","))
}

// GetConsumerMeterRefs returns the ConsumerMeterRef
func (site *Site) GetConsumerMeterRefs() []string {
	site.RLock()
	defer site.RUnlock()
	return site.Meters.ConsumerMetersRef
}

// SetConsumerMeterRefs sets the ConsumerMeterRef
func (site *Site) SetConsumerMeterRefs(ref []string) {
	site.Lock()
	defer site.Unlock()

	site.Meters.ConsumerMetersRef = ref
	settings.SetString(keys.ConsumerMeters, strings.Join(filterConfigurableMeter(ref), ","))
}

// GetExtMeterRefs returns the ExtMeterRef
func (site *Site) GetExtMeterRefs() []string {
	site.RLock()
	defer site.RUnlock()
	return site.Meters.ExtMetersRef
}

// SetExtMeterRefs sets the ExtMeterRef
func (site *Site) SetExtMeterRefs(ref []string) {
	site.Lock()
	defer site.Unlock()

	site.Meters.ExtMetersRef = ref
	settings.SetString(keys.ExtMeters, strings.Join(filterConfigurableMeter(ref), ","))
}

// GetCurtailerRefs returns the curtailment device references
func (site *Site) GetCurtailerRefs() []string {
	site.RLock()
	defer site.RUnlock()
	return site.CurtailersRef
}

// SetCurtailerRefs sets the curtailment device references
func (site *Site) SetCurtailerRefs(ref []string) {
	site.Lock()
	defer site.Unlock()

	site.CurtailersRef = ref
	settings.SetString(keys.Curtailers, strings.Join(filterConfigurableCurtailers(ref), ","))
}

// GetBatterySoc returns the current battery soc
func (site *Site) GetBatterySoc() float64 {
	site.RLock()
	defer site.RUnlock()
	return site.battery.Soc
}

// GetBatteryMaxDischargePower returns the current battery max discharge power
func (site *Site) GetBatteryMaxDischargePower() *float64 {
	site.RLock()
	defer site.RUnlock()
	if site.batteryMaxDischargePower == nil {
		return nil
	}
	return new(*site.batteryMaxDischargePower)
}

// Loadpoints returns the loadpoints as api interfaces.
// Disabled loadpoints are returned as nil to keep indexes stable.
func (site *Site) Loadpoints() []loadpoint.API {
	return lo.Map(site.loadpoints, func(lp *Loadpoint, _ int) loadpoint.API {
		if lp == nil {
			return nil
		}
		return lp
	})
}

// ActiveLoadpoints yields enabled loadpoints with their stable index
func (site *Site) ActiveLoadpoints() iter.Seq2[int, loadpoint.API] {
	return func(yield func(int, loadpoint.API) bool) {
		for id, lp := range site.loadpoints {
			if lp != nil && !yield(id, lp) {
				return
			}
		}
	}
}

func (site *Site) hasMeters() bool {
	return site.gridMeter != nil || len(site.pvMeters) > 0 || len(site.batteryMeters) > 0 || len(site.auxMeters) > 0 || len(site.extMeters) > 0
}

func (site *Site) IsConfigured() bool {
	return slices.ContainsFunc(site.loadpoints, func(lp *Loadpoint) bool { return lp != nil }) || site.hasMeters()
}

// activeLoadpoints returns the non-disabled loadpoints
func (site *Site) activeLoadpoints() []*Loadpoint {
	return lo.Filter(site.loadpoints, func(lp *Loadpoint, _ int) bool { return lp != nil })
}

// loadpointsAsCircuitDevices returns the loadpoints as circuit devices
func (site *Site) loadpointsAsCircuitDevices() []api.CircuitLoad {
	return lo.Map(site.activeLoadpoints(), func(lp *Loadpoint, _ int) api.CircuitLoad { return lp })
}

// Vehicles returns the site vehicles
func (site *Site) Vehicles() site.Vehicles {
	return &vehicles{log: site.log}
}

// GetCircuit returns the root circuit
func (site *Site) GetCircuit() api.Circuit {
	site.RLock()
	defer site.RUnlock()
	return site.circuit
}

// SetHEMS attaches the configured HEMS to the site and the root circuit
func (site *Site) SetHEMS(hems api.HEMS) {
	site.Lock()
	defer site.Unlock()
	site.hems = hems

	if site.circuit != nil {
		site.circuit.SetHEMS(hems)
	}
}

// GetPrioritySoc returns the PrioritySoc
func (site *Site) GetPrioritySoc() float64 {
	site.RLock()
	defer site.RUnlock()
	return site.prioritySoc
}

// SetPrioritySoc sets the PrioritySoc
func (site *Site) SetPrioritySoc(soc float64) error {
	site.Lock()
	defer site.Unlock()

	if len(site.batteryMeters) == 0 {
		return ErrBatteryNotConfigured
	}

	if site.bufferSoc != 0 && soc > site.bufferSoc {
		return errors.New("priority soc must be smaller or equal than buffer soc")
	}

	site.log.DEBUG.Println("set priority soc:", soc)

	if site.prioritySoc != soc {
		site.prioritySoc = soc
		settings.SetFloat(keys.PrioritySoc, site.prioritySoc)
		site.publish(keys.PrioritySoc, site.prioritySoc)
	}

	return nil
}

// GetBufferSoc returns the BufferSoc
func (site *Site) GetBufferSoc() float64 {
	site.RLock()
	defer site.RUnlock()
	return site.bufferSoc
}

// SetBufferSoc sets the BufferSoc
func (site *Site) SetBufferSoc(soc float64) error {
	site.Lock()
	defer site.Unlock()

	if len(site.batteryMeters) == 0 {
		return ErrBatteryNotConfigured
	}

	if soc != 0 && soc < site.prioritySoc {
		return errors.New("buffer soc must not be smaller than priority soc")
	}

	if site.bufferStartSoc != 0 && soc > site.bufferStartSoc {
		return errors.New("buffer soc must be smaller or equal than buffer start soc")
	}

	site.log.DEBUG.Println("set buffer soc:", soc)

	if site.bufferSoc != soc {
		site.bufferSoc = soc
		settings.SetFloat(keys.BufferSoc, site.bufferSoc)
		site.publish(keys.BufferSoc, site.bufferSoc)
	}

	return nil
}

// GetBufferStartSoc returns the BufferStartSoc
func (site *Site) GetBufferStartSoc() float64 {
	site.RLock()
	defer site.RUnlock()
	return site.bufferStartSoc
}

// SetBufferStartSoc sets the BufferStartSoc
func (site *Site) SetBufferStartSoc(soc float64) error {
	site.Lock()
	defer site.Unlock()

	if len(site.batteryMeters) == 0 {
		return ErrBatteryNotConfigured
	}

	if soc != 0 && soc < site.bufferSoc {
		return errors.New("buffer start soc must be larger than buffer soc")
	}

	site.log.DEBUG.Println("set buffer start soc:", soc)

	if site.bufferStartSoc != soc {
		site.bufferStartSoc = soc
		settings.SetFloat(keys.BufferStartSoc, site.bufferStartSoc)
		site.publish(keys.BufferStartSoc, site.bufferStartSoc)
	}

	return nil
}

// GetGridPower returns the most recent grid power reading in W (positive = import)
func (site *Site) GetGridPower() float64 {
	site.RLock()
	defer site.RUnlock()
	return site.gridPower
}

// GetResidualPower returns the ResidualPower
func (site *Site) GetResidualPower() float64 {
	site.RLock()
	defer site.RUnlock()
	return site.ResidualPower
}

// SetResidualPower sets the ResidualPower
func (site *Site) SetResidualPower(power float64) error {
	site.log.DEBUG.Println("set residual power:", power)

	site.Lock()
	defer site.Unlock()

	if site.ResidualPower != power {
		site.ResidualPower = power
		settings.SetFloat(keys.ResidualPower, site.ResidualPower)
		site.publish(keys.ResidualPower, site.ResidualPower)
	}

	return nil
}

// GetPriorityStrategy returns the loadpoint priority sub-ordering strategy
func (site *Site) GetPriorityStrategy() api.PriorityStrategy {
	site.RLock()
	defer site.RUnlock()
	return site.priorityStrategy
}

// SetPriorityStrategy sets the loadpoint priority sub-ordering strategy
func (site *Site) SetPriorityStrategy(strategy api.PriorityStrategy) error {
	site.Lock()
	defer site.Unlock()

	if !strategy.IsAPriorityStrategy() {
		return fmt.Errorf("invalid priority strategy: %d", strategy)
	}

	site.log.DEBUG.Printf("set priority strategy: %s", strategy)

	if site.priorityStrategy != strategy {
		site.priorityStrategy = strategy
		settings.SetString(keys.PriorityStrategy, strategy.String())
		site.publish(keys.PriorityStrategy, site.priorityStrategy)
	}

	return nil
}

// GetPriorityBasis returns the priority strategy basis (percent, energy)
func (site *Site) GetPriorityBasis() api.PriorityBasis {
	site.RLock()
	defer site.RUnlock()
	return site.priorityBasis
}

// SetPriorityBasis sets the priority strategy basis (percent, energy)
func (site *Site) SetPriorityBasis(basis api.PriorityBasis) error {
	site.Lock()
	defer site.Unlock()

	if !basis.IsAPriorityBasis() {
		return fmt.Errorf("invalid priority basis: %d", basis)
	}

	site.log.DEBUG.Printf("set priority basis: %s", basis)

	if site.priorityBasis != basis {
		site.priorityBasis = basis
		settings.SetString(keys.PriorityBasis, basis.String())
		site.publish(keys.PriorityBasis, site.priorityBasis)
	}

	return nil
}

// GetPriorityHysteresis returns the priority sub-ordering deadband (soc-% or kWh per basis)
func (site *Site) GetPriorityHysteresis() int {
	site.RLock()
	defer site.RUnlock()
	return site.priorityHysteresis
}

// SetPriorityHysteresis sets the priority sub-ordering deadband (soc-% or kWh per basis)
func (site *Site) SetPriorityHysteresis(hysteresis int) error {
	site.Lock()
	defer site.Unlock()

	if hysteresis < 0 || hysteresis > 99 {
		return fmt.Errorf("invalid priority hysteresis: %d (must be 0..99)", hysteresis)
	}

	site.log.DEBUG.Println("set priority hysteresis:", hysteresis)

	if site.priorityHysteresis != hysteresis {
		site.priorityHysteresis = hysteresis
		settings.SetInt(keys.PriorityHysteresis, int64(site.priorityHysteresis))
		site.publish(keys.PriorityHysteresis, site.priorityHysteresis)
	}

	return nil
}

// GetGridExportLimit returns the static grid export power limit in W (0 = disabled)
func (site *Site) GetGridExportLimit() float64 {
	site.RLock()
	defer site.RUnlock()
	return site.gridExportLimit
}

// SetGridExportLimit sets the static grid export power limit in W (0 = disabled)
func (site *Site) SetGridExportLimit(power float64) error {
	if power < 0 {
		return fmt.Errorf("invalid grid export limit: %g", power)
	}

	site.Lock()
	changed := site.gridExportLimit != power
	if changed {
		site.gridExportLimit = power
	}
	site.Unlock()

	if changed {
		site.log.DEBUG.Println("set grid export limit:", power)
		settings.SetFloat(keys.GridExportLimit, power)
		site.publish(keys.GridExportLimit, power)

		// re-run the optimizer so the new limit takes effect immediately
		site.optimizerTrigger(true)
	}

	return nil
}

// GetProfilePercentile returns the percentile of the historic energy profiles in %, nil = average
func (site *Site) GetProfilePercentile() *float64 {
	if v, err := settings.Float(keys.ProfilePercentile); err == nil {
		return &v
	}
	return nil
}

// SetProfilePercentile sets the percentile of the historic energy profiles in %, nil = average
func (site *Site) SetProfilePercentile(percentile *float64) error {
	if percentile == nil {
		if err := settings.Delete(keys.ProfilePercentile); err != nil {
			return err
		}
	} else {
		if *percentile < 0 || *percentile > 100 {
			return fmt.Errorf("invalid profile percentile: %g", *percentile)
		}
		settings.SetFloat(keys.ProfilePercentile, *percentile)
	}

	site.publish(keys.ProfilePercentile, percentile)

	// re-run the optimizer so the new profile takes effect immediately
	site.optimizerTrigger(true)

	return nil
}

// GetTariff returns the respective tariff if configured or nil
func (site *Site) GetTariff(tariff api.TariffUsage) api.Tariff {
	site.RLock()
	defer site.RUnlock()
	return site.tariffs.Get(tariff)
}

// GetBatteryDischargeControl returns the battery control mode (no discharge only).
// The optimizer replaces it in automatic mode, so it reads as disabled.
func (site *Site) GetBatteryDischargeControl() bool {
	if site.Automatic() {
		return false
	}

	site.RLock()
	defer site.RUnlock()
	return site.batteryDischargeControl
}

// SetBatteryDischargeControl sets the battery control mode (no discharge only)
func (site *Site) SetBatteryDischargeControl(val bool) error {
	if site.Automatic() {
		return ErrOptimizerAutomatic
	}

	return site.setBatteryDischargeControl(val)
}

func (site *Site) setBatteryDischargeControl(val bool) error {
	site.log.DEBUG.Println("set battery discharge control:", val)

	if !site.hasBatteryControl() {
		return ErrBatteryControlNotAvailable
	}

	site.Lock()
	defer site.Unlock()

	if site.batteryDischargeControl != val {
		site.batteryDischargeControl = val
		settings.SetBool(keys.BatteryDischargeControl, val)
		site.publish(keys.BatteryDischargeControl, val)
	}

	return nil
}

// GetBatteryGridDischarge returns whether the battery may discharge to grid (experimental)
func (site *Site) GetBatteryGridDischarge() bool {
	site.RLock()
	defer site.RUnlock()
	return site.batteryGridDischarge
}

// SetBatteryGridDischarge sets whether the battery may discharge to grid (experimental)
func (site *Site) SetBatteryGridDischarge(val bool) error {
	site.log.DEBUG.Println("set battery grid discharge:", val)

	if !site.hasBatteryControl() {
		return ErrBatteryControlNotAvailable
	}

	site.Lock()
	changed := site.batteryGridDischarge != val
	if changed {
		site.batteryGridDischarge = val
		settings.SetBool(keys.BatteryGridDischarge, val)
		site.publish(keys.BatteryGridDischarge, val)
	}
	site.Unlock()

	if changed {
		// re-run the optimizer so the new discharge mode takes effect immediately
		site.optimizerTrigger(true)

		// drop the limit, it is meaningless without the opt-in
		if !val {
			return site.SetBatteryGridDischargeLimit(nil)
		}
	}

	return nil
}

// GetSolarAdjusted returns if the solar forecast is adjusted to real production data
func (site *Site) GetSolarAdjusted() bool {
	site.RLock()
	defer site.RUnlock()
	return site.solarAdjusted
}

// SetSolarAdjusted sets if the solar forecast is adjusted to real production data
func (site *Site) SetSolarAdjusted(val bool) {
	site.log.DEBUG.Println("set solar adjusted:", val)

	site.Lock()
	defer site.Unlock()

	if site.solarAdjusted != val {
		site.solarAdjusted = val
		settings.SetBool(keys.SolarAdjusted, val)
		site.publish(keys.SolarAdjusted, val)

		// re-run the optimizer so the adjusted forecast takes effect immediately
		site.optimizerTrigger(true)
	}
}

// The optimizer replaces the limit in automatic mode, so it reads as unset.
func (site *Site) GetBatteryGridChargeLimit() *float64 {
	if site.Automatic() {
		return nil
	}

	site.RLock()
	defer site.RUnlock()
	return site.batteryGridChargeLimit
}

func (site *Site) SetBatteryGridChargeLimit(val *float64) error {
	if site.Automatic() {
		return ErrOptimizerAutomatic
	}

	return site.setBatteryGridChargeLimit(val)
}

func (site *Site) setBatteryGridChargeLimit(val *float64) error {
	site.log.DEBUG.Println("set grid charge limit:", printPtr("%.3f", val))

	if !site.hasBatteryControl() {
		return ErrBatteryControlNotAvailable
	}

	site.Lock()
	defer site.Unlock()

	if !ptrValueEqual(site.batteryGridChargeLimit, val) {
		site.batteryGridChargeLimit = val

		if val == nil {
			settings.SetString(keys.BatteryGridChargeLimit, "")
		} else {
			settings.SetFloat(keys.BatteryGridChargeLimit, *val)
		}
		site.publish(keys.BatteryGridChargeLimit, val)

		// re-run the optimizer so the new limit takes effect immediately
		site.optimizerTrigger(true)
	}

	return nil
}

func (site *Site) GetBatteryGridDischargeLimit() *float64 {
	site.RLock()
	defer site.RUnlock()
	return site.batteryGridDischargeLimit
}

func (site *Site) SetBatteryGridDischargeLimit(val *float64) error {
	site.log.DEBUG.Println("set grid discharge limit:", printPtr("%.3f", val))

	if !site.hasBatteryControl() {
		return ErrBatteryControlNotAvailable
	}

	// a limit can only be set while the opt-in is on, so it can never outlive it
	if val != nil && !site.GetBatteryGridDischarge() {
		return ErrBatteryGridDischargeNotAvailable
	}

	site.Lock()
	defer site.Unlock()

	if !ptrValueEqual(site.batteryGridDischargeLimit, val) {
		site.batteryGridDischargeLimit = val

		if val == nil {
			settings.SetString(keys.BatteryGridDischargeLimit, "")
		} else {
			settings.SetFloat(keys.BatteryGridDischargeLimit, *val)
		}
		site.publish(keys.BatteryGridDischargeLimit, val)
	}

	return nil
}

// GetOptimizerChargingStrategy returns the optimizer grid charging strategy,
// falling back to the default when unset.
func (site *Site) GetOptimizerChargingStrategy() string {
	site.RLock()
	defer site.RUnlock()
	if site.optimizerChargingStrategy == "" {
		return defaultOptimizerChargingStrategy
	}
	return site.optimizerChargingStrategy
}

// SetOptimizerChargingStrategy validates and persists the optimizer grid
// charging strategy and re-runs the optimizer when it changes.
func (site *Site) SetOptimizerChargingStrategy(strategy string) error {
	if !slices.Contains(optimizerChargingStrategies, strategy) {
		return fmt.Errorf("invalid optimizer charging strategy: %s", strategy)
	}

	site.Lock()
	changed := site.optimizerChargingStrategy != strategy
	if changed {
		site.optimizerChargingStrategy = strategy
	}
	site.Unlock()

	if changed {
		site.log.DEBUG.Println("set optimizer charging strategy:", strategy)
		settings.SetString(keys.OptimizerChargingStrategy, strategy)
		site.publish(keys.OptimizerChargingStrategy, strategy)

		// re-run the optimizer so the new strategy takes effect immediately
		site.optimizerTrigger(true)
	}

	return nil
}

// defaultRiskProfile applies until a risk profile is set or removed
var defaultRiskProfile = api.RiskProfile{Solar: 0.3, Demand: 0.2, Budget: 8}

// GetOptimizerRiskProfile returns the forecast uncertainty the optimizer hedges against, nil = none
func (site *Site) GetOptimizerRiskProfile() *api.RiskProfile {
	// default if never set, a removed profile is stored as null
	res := new(defaultRiskProfile)
	_ = settings.Json(keys.OptimizerRiskProfile, &res)
	return res
}

// SetOptimizerRiskProfile sets the forecast uncertainty the optimizer hedges against, nil = none
func (site *Site) SetOptimizerRiskProfile(profile *api.RiskProfile) error {
	if profile != nil {
		if err := profile.Validate(); err != nil {
			return err
		}
	}

	if err := settings.SetJson(keys.OptimizerRiskProfile, profile); err != nil {
		return err
	}

	site.publish(keys.OptimizerRiskProfile, profile)

	// re-run the optimizer so the new profile takes effect immediately
	site.optimizerTrigger(true)

	return nil
}

// GetBatteryMode returns the battery mode
func (site *Site) GetBatteryMode() api.BatteryMode {
	site.RLock()
	defer site.RUnlock()
	return site.batteryMode
}

// GetBatteryModeExternal returns the external battery mode
func (site *Site) GetBatteryModeExternal() api.BatteryMode {
	site.RLock()
	defer site.RUnlock()
	return site.batteryModeExternal
}

// SetBatteryModeExternal sets the external battery mode
func (site *Site) SetBatteryModeExternal(mode api.BatteryMode) error {
	site.log.DEBUG.Printf("set external battery mode: %s", mode.String())

	if !site.hasBatteryControl() {
		return ErrBatteryControlNotAvailable
	}

	site.Lock()
	defer site.Unlock()

	if mode != site.batteryModeExternal {
		site.batteryModeExternal = mode
		site.publish(keys.BatteryModeExternal, mode)
	}

	// reset timer
	if mode != api.BatteryUnknown {
		site.batteryModeExternalTimer = time.Now()
	}

	return nil
}

// expireBatteryModeExternal releases the external battery mode on the first update more
// than a minute after the last call. The timer stays set, so the battery returns to normal.
func (site *Site) expireBatteryModeExternal() {
	site.Lock()
	defer site.Unlock()

	if site.batteryModeExternal != api.BatteryUnknown && time.Since(site.batteryModeExternalTimer) > time.Minute {
		site.log.DEBUG.Println("external battery mode expired")
		site.batteryModeExternal = api.BatteryUnknown
		site.publish(keys.BatteryModeExternal, api.BatteryUnknown)
	}
}
