package loadpoint

import (
	"time"

	"github.com/evcc-io/evcc/api"
)

//go:generate go tool mockgen -package loadpoint -destination mock.go -mock_names API=MockAPI github.com/evcc-io/evcc/core/loadpoint API

// Controller gives access to loadpoint
type Controller interface {
	LoadpointControl(API)
}

// AlwaysChargeActive reports if the loadpoint is forced to draw at least min power
func AlwaysChargeActive(lp API) bool {
	return lp.GetMode() == api.ModeSmart && lp.GetAlwaysCharge().Active()
}

// SurplusFlexible reports if the loadpoint charges flexibly from surplus, i.e. smart mode without always charge
func SurplusFlexible(lp API) bool {
	return lp.GetMode() == api.ModeSmart && !lp.GetAlwaysCharge().Active()
}

// PlanGoal is a vehicle plan's soc goal and finish time
type PlanGoal struct {
	Time time.Time `json:"time"`
	Soc  int       `json:"soc"`
}

// API is the external loadpoint API
type API interface {
	//
	// status
	//

	// GetStatus returns the charging status
	GetStatus() api.ChargeStatus

	//
	// references
	//

	// GetChargerRef returns the loadpoint charger
	GetChargerRef() string
	// SetChargerRef sets the loadpoint charger
	SetChargerRef(string)
	// GetMeterRef returns the loadpoint meter
	GetMeterRef() string
	// SetMeterRef sets the loadpoint meter
	SetMeterRef(string)
	// GetTempSensorRef returns the loadpoint temp sensor
	GetTempSensorRef() string
	// SetTempSensorRef sets the loadpoint temp sensor
	SetTempSensorRef(string)
	// GetCircuitRef returns the loadpoint circuit
	GetCircuitRef() string
	// SetCircuitRef sets the loadpoint circuit
	SetCircuitRef(string)
	// GetCircuit returns the loadpoint circuit
	GetCircuit() api.Circuit
	// GetDefaultVehicleRef returns the loadpoint default vehicle
	GetDefaultVehicleRef() string
	// SetDefaultVehicleRef sets the loadpoint default vehicle
	SetDefaultVehicleRef(string)

	//
	// settings
	//

	// GetTitle returns the loadpoint title
	GetTitle() string
	// SetTitle sets the loadpoint title
	SetTitle(string)
	// GetPriority returns the priority
	GetPriority() int
	// SetPriority sets the priority
	SetPriority(int)
	// GetMinCurrent returns the min charging current
	GetMinCurrent() float64
	// SetMinCurrent sets the min charging current
	SetMinCurrent(float64) error
	// GetMaxCurrent returns the max charging current
	GetMaxCurrent() float64
	// SetMaxCurrent sets the max charging current
	SetMaxCurrent(float64) error

	// GetMode returns the current charge mode
	GetMode() api.ChargeMode
	// SetMode sets the charge mode
	SetMode(api.ChargeMode)
	// GetAlwaysCharge returns the always charge state
	GetAlwaysCharge() api.AlwaysCharge
	// SetAlwaysCharge sets the always charge state
	SetAlwaysCharge(api.AlwaysCharge) error
	// GetDefaultMode returns the default charge mode (for reset)
	GetDefaultMode() api.ChargeMode
	// SetDefaultMode sets the default charge mode (for reset)
	SetDefaultMode(api.ChargeMode)
	// GetPhases returns the enabled phases
	GetPhases() int
	// GetPhasesConfigured returns the configured phases
	GetPhasesConfigured() int
	// SetPhasesConfigured sets the configured phases
	SetPhasesConfigured(int) error
	// ActivePhases returns the active phases for the current vehicle
	ActivePhases() int

	// GetLimitSoc returns the session limit soc
	GetLimitSoc() int
	// SetLimitSoc sets the session limit soc
	SetLimitSoc(soc int)
	// GetLimitEnergy returns the session limit energy
	GetLimitEnergy() float64
	// SetLimitEnergy sets the session limit energy
	SetLimitEnergy(energy float64)
	// GetMinSoc returns the loadpoint min soc (heating: min temperature)
	GetMinSoc() int
	// SetMinSoc sets the loadpoint min soc (heating: min temperature)
	SetMinSoc(soc int)

	//
	// effective values
	//

	// EffectivePriority returns the effective priority
	EffectivePriority() int
	// EffectiveLimitSoc returns the effective session limit soc
	EffectiveLimitSoc() int
	// EffectivePlanId returns the effective plan id
	EffectivePlanId() int
	// EffectivePlanTime returns the effective plan time
	EffectivePlanTime() time.Time
	// EffectiveMinPower returns the min charging power for the minimum active phases
	EffectiveMinPower() float64
	// EffectiveMaxPower returns the max charging power taking active phases into account
	EffectiveMaxPower() float64
	// PlanMaxPower returns the max charging power assumed for plan durations
	PlanMaxPower() float64
	// PvChargeStarting reports a PV loadpoint claiming surplus but not yet drawing it
	PvChargeStarting() bool
	// EffectivePlanStrategy returns the effective plan strategy
	EffectivePlanStrategy() api.PlanStrategy
	// PublishEffectiveValues publishes effective values for currently attached vehicle
	PublishEffectiveValues()

	//
	// plan
	//

	// GetPlanEnergy returns the charge plan energy
	GetPlanEnergy() (time.Time, float64)
	// SetPlanEnergy sets the charge plan energy
	SetPlanEnergy(time.Time, float64) error
	// ClearPlanLock clears the locked plan goal
	ClearPlanLock()
	// RequestUpdate triggers an immediate loadpoint update, non-blocking and safe to call while holding locks
	RequestUpdate()
	// GetPlanGoal returns the plan goal and if the goal is soc based
	GetPlanGoal() (float64, bool)
	// GetSocPlanGoals returns the soc goals of all vehicle plans, repeating plans for each occurrence within a week
	GetSocPlanGoals() []PlanGoal
	// GetPlanRemainingEnergy returns the energy plan's missing energy in kWh
	GetPlanRemainingEnergy() float64
	// GetPlanRequiredDuration returns required duration of plan to reach the goal from current state
	GetPlanRequiredDuration(goal, maxPower float64) time.Duration
	// GetPlanStrategy returns the plan strategy
	GetPlanStrategy() api.PlanStrategy
	// SetPlanStrategy sets the plan strategy
	SetPlanStrategy(api.PlanStrategy) error
	// SocBasedPlanning determines if the planner is soc based
	SocBasedPlanning() bool
	// GetPlan creates a charging plan
	GetPlan(targetTime time.Time, requiredDuration, precondition time.Duration, continuous bool) api.Rates
	// EffectivePlan returns the charging plan in effect, its average power and true if the optimizer created it
	EffectivePlan(planTime time.Time, requiredDuration time.Duration, strategy api.PlanStrategy) (api.Rates, float64, bool)

	// GetSocConfig returns the soc poll settings
	GetSocConfig() SocConfig
	// SetSocConfig sets the soc poll settings
	SetSocConfig(soc SocConfig)

	// GetUI returns the display-only ui settings
	GetUI() UIConfig
	// SetUI sets the display-only ui settings
	SetUI(ui UIConfig)

	// GetThresholds returns the PV mode threshold settings
	GetThresholds() ThresholdsConfig
	// SetThresholds sets the PV mode threshold settings
	SetThresholds(thresholds ThresholdsConfig)
	// GetEnableThreshold gets the loadpoint enable threshold
	GetEnableThreshold() float64
	// SetEnableThreshold sets loadpoint enable threshold
	SetEnableThreshold(threshold float64)
	// GetDisableThreshold gets the loadpoint disable threshold
	GetDisableThreshold() float64
	// SetDisableThreshold sets loadpoint disable threshold
	SetDisableThreshold(threshold float64)

	// GetEnableDelay gets the loadpoint enable delay
	GetEnableDelay() time.Duration
	// SetEnableDelay sets loadpoint enable delay
	SetEnableDelay(delay time.Duration)
	// GetDisableDelay gets the loadpoint disable delay
	GetDisableDelay() time.Duration
	// SetDisableDelay sets loadpoint disable delay
	SetDisableDelay(delay time.Duration)

	// GetBatteryBoost returns the battery boost
	GetBatteryBoost() int
	// SetBatteryBoost sets the battery boost
	SetBatteryBoost(enable bool) error
	// GetBatteryBoostLimit returns the battery boost soc limit
	GetBatteryBoostLimit() int
	// SetBatteryBoostLimit sets the battery boost soc limit
	SetBatteryBoostLimit(int)

	//
	// smart grid charging
	//

	// GetSmartCostLimit return the smart cost limit
	GetSmartCostLimit() *float64
	// SetSmartCostLimit sets the smart cost limit
	SetSmartCostLimit(limit *float64) error

	// GetSolarShare gets the solar share
	GetSolarShare() float64
	// SetSolarShare sets the solar share
	SetSolarShare(share float64)
	// GetSolarShareHysteresis gets the amount the solar share may drop below its setting before charging stops
	GetSolarShareHysteresis() float64
	// SetSolarShareHysteresis sets the amount the solar share may drop below its setting before charging stops
	SetSolarShareHysteresis(hysteresis float64)

	// GetDemandPredictor returns the heating demand predictor, empty for the charger default
	GetDemandPredictor() string
	// SetDemandPredictor sets the heating demand predictor, empty for the charger default
	SetDemandPredictor(predictor string)

	// GetSmartFeedInPriorityLimit return the smart feed-in limit
	GetSmartFeedInPriorityLimit() *float64
	// SetSmartFeedInPriorityLimit sets the smart feed-in limit
	SetSmartFeedInPriorityLimit(limit *float64) error

	//
	// power and energy
	//

	// HasChargeMeter determines if a physical charge meter is attached
	HasChargeMeter() bool
	// GetChargePower returns the current charging power
	GetChargePower() float64
	// GetChargePowerFlexibility returns the flexible amount of current charging power
	GetChargePowerFlexibility(rates api.Rates) float64
	// GetMaxPhaseCurrent returns max phase current
	GetMaxPhaseCurrent() float64

	//
	// charge progress
	//

	// IsFastChargingActive indicates if fast charging with maximum power is active
	IsFastChargingActive() bool
	// GetRemainingDuration is the estimated remaining charging duration
	GetRemainingDuration() time.Duration
	// GetRemainingEnergy is the remaining charge energy in kWh
	GetRemainingEnergy() float64
	// GetChargedEnergy returns session charge energy in Wh
	GetChargedEnergy() float64

	//
	// vehicles
	//

	// GetVehicle gets the active vehicle
	GetVehicle() api.Vehicle
	// SetVehicle sets the active vehicle
	SetVehicle(vehicle api.Vehicle)
	// StartVehicleDetection allows triggering vehicle detection for debugging purposes
	StartVehicleDetection()
	// GetSoc returns the last vehicle or charger soc in %
	GetSoc() float64
}
