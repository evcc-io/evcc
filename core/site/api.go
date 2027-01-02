package site

import (
	"iter"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/loadpoint"
)

// publisher gives access to the site's publish function
type Publisher interface {
	Publish(key string, val any)
}

// API is the external site API
type API interface {
	Publisher

	Loadpoints() []loadpoint.API
	ActiveLoadpoints() iter.Seq2[int, loadpoint.API]
	Vehicles() Vehicles
	Optimize()
	// Automatic returns true if the optimizer controls the home battery instead of only advising
	Automatic() bool
	// AutomaticLoadpoints returns true if the optimizer controls the loadpoints as well
	AutomaticLoadpoints() bool

	// Meta
	GetTitle() string
	SetTitle(string)
	GetCountry() string
	SetCountry(string)
	GetGridConnection() string
	SetGridConnection(string)

	// Config
	GetGridMeterRef() string
	SetGridMeterRef(string)
	GetCurtailerRefs() []string
	SetCurtailerRefs([]string)
	GetPVMeterRefs() []string
	SetPVMeterRefs([]string)
	GetBatteryMeterRefs() []string
	SetBatteryMeterRefs([]string)
	GetAuxMeterRefs() []string
	SetAuxMeterRefs([]string)
	GetExtMeterRefs() []string
	SetExtMeterRefs([]string)
	GetConsumerMeterRefs() []string
	SetConsumerMeterRefs([]string)

	// circuits
	GetCircuit() api.Circuit

	//
	// battery
	//

	GetBatterySoc() float64
	GetBatteryMaxDischargePower() *float64
	GetPrioritySoc() float64
	SetPrioritySoc(float64) error
	GetBufferSoc() float64
	SetBufferSoc(float64) error
	GetBufferStartSoc() float64
	SetBufferStartSoc(float64) error

	// GetBatteryGridChargeLimit get the grid charge limit
	GetBatteryGridChargeLimit() *float64
	// SetBatteryGridChargeLimit sets the grid charge limit
	SetBatteryGridChargeLimit(limit *float64) error
	// GetBatteryGridDischargeLimit get the grid discharge (feed-in) limit
	GetBatteryGridDischargeLimit() *float64
	// SetBatteryGridDischargeLimit sets the grid discharge (feed-in) limit
	SetBatteryGridDischargeLimit(limit *float64) error

	// GetOptimizerChargingStrategy gets the optimizer grid charging strategy
	GetOptimizerChargingStrategy() string
	// SetOptimizerChargingStrategy sets the optimizer grid charging strategy
	SetOptimizerChargingStrategy(strategy string) error
	// GetOptimizerRiskProfile gets the forecast uncertainty the optimizer hedges against, nil = none
	GetOptimizerRiskProfile() *api.RiskProfile
	// SetOptimizerRiskProfile sets the forecast uncertainty the optimizer hedges against, nil = none
	SetOptimizerRiskProfile(profile *api.RiskProfile) error

	//
	// power and energy
	//

	GetGridPower() float64
	GetResidualPower() float64
	SetResidualPower(float64) error
	GetGridExportLimit() float64
	SetGridExportLimit(float64) error
	GetGridPeakBaseline() float64
	SetGridPeakBaseline(float64) error
	GetProfilePercentile() *float64
	SetProfilePercentile(*float64) error

	//
	// tariffs and costs
	//

	// GetTariff returns the respective tariff
	GetTariff(api.TariffUsage) api.Tariff

	//
	// forecast
	//

	// GetSolarAdjusted returns if the solar forecast is adjusted to real production data
	GetSolarAdjusted() bool
	// SetSolarAdjusted sets if the solar forecast is adjusted to real production data
	SetSolarAdjusted(bool)
	// SolarSurplus returns the forecast solar power (W) left for the loadpoint
	SolarSurplus(loadpoint.API) api.Rates
	// LoadManagementPower returns the power (W) the circuits leave for the loadpoint's plan until the given time
	LoadManagementPower(loadpoint.API, time.Time) api.Rates

	//
	// battery control
	//

	GetBatteryDischargeControl() bool
	SetBatteryDischargeControl(bool) error
	GetBatteryGridDischarge() bool
	SetBatteryGridDischarge(bool) error

	//
	// battery control external
	//

	// GetBatteryModeExternal returns the external battery mode
	GetBatteryModeExternal() api.BatteryMode
	// SetBatteryModeExternal sets the external battery mode
	SetBatteryModeExternal(api.BatteryMode) error
}
