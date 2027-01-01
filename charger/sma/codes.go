// Package sma contains channels and codes shared by all SMA EV Charger and eCharger protocols
package sma

import (
	"fmt"
	"math"
	"strconv"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util/grid"
)

// Channel ids as used by the REST and SEMP parameter interfaces
const (
	OperationEVehChaStt  = "Measurement.Operation.EVeh.ChaStt"
	ChaSessWhIn          = "Measurement.ChaSess.WhIn"
	ChrgActChaMod        = "Parameter.Chrg.ActChaMod"
	ChrgAMinCha          = "Parameter.Chrg.AMinCha"
	ChrgAMaxAsym         = "Parameter.Chrg.WModCfg.AmpCtlAsym.AMaxAsym"
	ChrgAmpCtlAsymEna    = "Parameter.Chrg.WModCfg.AmpCtlAsym.Ena"
	NameplateARtg        = "Parameter.Nameplate.ARtg"
	NameplateModelStr    = "Parameter.Nameplate.ModelStr"
	NameplatePkgRev      = "Parameter.Nameplate.PkgRev"
	ChrgChrgApv          = "Parameter.Chrg.ChrgApv"
	ChrgChrgLok          = "Parameter.Chrg.ChrgLok"
	ChrgMinSwTm          = "Parameter.Chrg.MinSwTm"
	ChrgStpWhenFl        = "Parameter.Chrg.StpWhenFl"
	ChrgUseEnergyMeter   = "Parameter.Chrg.UseEnergyMeter"
	InverterAcALim       = "Parameter.Inverter.AcALim"
	InverterWMaxIn       = "Parameter.Inverter.WMaxIn"
	InverterWMaxInRtg    = "Parameter.Inverter.WMaxInRtg"
	InverterOutPhs       = "Parameter.Inverter.OutPhs"
	InverterVRef         = "Parameter.Inverter.PlntCtl.VRef"
	InverterVAMaxAsym    = "Parameter.Inverter.WModCfg.WCtlAsym.VAMaxAsym"
	InverterWCtlAsymEna  = "Parameter.Inverter.WModCfg.WCtlAsym.Ena"
	InverterCtlComMssMod = "Parameter.Inverter.CtlComCfg.WCtlCom.CtlComMssMod"
	InverterTmsOutPrc    = "Parameter.Inverter.CtlComCfg.WCtlCom.TmsOutPrc"
	SetpointWSptMax      = "Setpoint.PlantControl.Inverter.WModCfg.WCtlComCfg.WSptMax"
	SetpointWSptMin      = "Setpoint.PlantControl.Inverter.WModCfg.WCtlComCfg.WSptMin"
)

// currentStep is the resolution the charger rounds the phase current derived from the setpoint to
const currentStep = 0.1

// Limits describe the charger's power range for the 1p/3p decision
type Limits struct {
	MinCurrent float64 // Parameter.Chrg.AMinCha
	Voltage    float64 // Parameter.Inverter.PlntCtl.VRef
}

// CurrentToPower converts per-phase current to total power at the nominal voltage
func (l Limits) CurrentToPower(current float64, phases int) float64 {
	return current * grid.Factor(phases) * l.Voltage
}

// phaseCurrent returns the phase current from which the charger selects 3p, as specified by SMA
func (l Limits) phaseCurrent() float64 {
	return math.Round(l.MinCurrent*105) / 100
}

// phasePower returns the 3p setpoint power for the phase current as the charger calculates it
func (l Limits) phasePower(current float64) float64 {
	return current * 3 * l.Voltage
}

// PhaseThreshold returns the setpoint power from which the charger always selects 3p
func (l Limits) PhaseThreshold() float64 {
	return l.phasePower(l.phaseCurrent())
}

// Phases returns the phases the charger selects for the setpoint power, the current phases within its hysteresis
func (l Limits) Phases(power float64, phases int) int {
	switch {
	case power < l.phasePower(l.phaseCurrent()-currentStep/2):
		return 1
	case power >= l.PhaseThreshold():
		return 3
	default:
		return phases
	}
}

// PhasePower limits the setpoint power to the side of the threshold that selects the requested phases,
// 1p one current step below to stay clear of the charger's rounding
func (l Limits) PhasePower(power float64, phases int) float64 {
	if phases == 1 {
		return min(power, math.Floor(l.phasePower(l.phaseCurrent()-currentStep)))
	}
	return max(power, math.Ceil(l.PhaseThreshold()))
}

// PhaseMinMaxPower returns the setpoint power range for the phases within minPower and maxPower, 0 if unknown.
// With switchable phases the range stays on the side of the threshold that selects these phases.
func (l Limits) PhaseMinMaxPower(phases int, switchable bool, minPower, maxPower float64) (float64, float64) {
	lo, hi := max(l.CurrentToPower(l.MinCurrent, phases), minPower), maxPower

	if switchable {
		lo = l.PhasePower(lo, phases)
		if phases == 1 {
			hi = l.PhasePower(hi, phases)
			if maxPower == 0 {
				hi = l.PhasePower(math.Inf(1), phases)
			}
		}
	}

	if hi > 0 && lo > hi {
		return 0, 0
	}

	return lo, hi
}

// Code is an SMA enum value
type Code uint32

// String returns the decimal representation used by the REST and SEMP interfaces
func (c Code) String() string {
	return strconv.FormatUint(uint64(c), 10)
}

// ParseCode parses the decimal representation used by the REST and SEMP interfaces
func ParseCode(s string) (Code, error) {
	c, err := strconv.ParseUint(s, 10, 32)
	return Code(c), err
}

// Generic values, e.g. Parameter.Chrg.ChrgLok (access management) and Parameter.Chrg.StpWhenFl
const (
	Yes Code = 1129
	No  Code = 1130
)

// Generic switch values, e.g. Parameter.Inverter.WModCfg.WCtlAsym.Ena
const (
	Off Code = 303
	On  Code = 308
)

// Measurement.Operation.EVeh.ChaStt
const (
	Warning             Code = 200106 // Warnung
	NotConnected        Code = 200111 // nicht verbunden
	SleepMode           Code = 200112 // schlafend
	ActiveMode          Code = 200113 // Laden aktiv
	ChargeTargetReached Code = 200114 // Ladeziel erreicht
	StationFault        Code = 200115 // Fehler
	StationLocked       Code = 5169   // gesperrt, connected and waiting for charging release
)

// Parameter.Chrg.ActChaMod
const (
	BoostCharging     Code = 4718 // Schnellladen
	OptimizedCharging Code = 4719 // Laden mit PV-Überschuss
	SetpointCharging  Code = 4720 // Laden mit Zielvorgabe
	ChargeStop        Code = 4721 // Ladestopp
)

// Parameter.Chrg.ChrgApv
const (
	ChargingLock    Code = 5171 // Ladesperre
	ChargingRelease Code = 5172 // Ladefreigabe
)

// Parameter.Chrg.MinSwTm
const (
	SwitchingTime120s Code = 6715 // 120 s
	SwitchingTime90s  Code = 6716 // 90 s
	SwitchingTime60s  Code = 6717 // 60 s
	SwitchingTime30s  Code = 6718 // 30 s
	SwitchingTime15s  Code = 6719 // 15 s
)

// Parameter.Inverter.OutPhs, single phase installations
const (
	PhaseL1 Code = 325
	PhaseL2 Code = 327
	PhaseL3 Code = 329
)

// Parameter.Inverter.CtlComCfg.WCtlCom.CtlComMssMod
const (
	KeepValues     Code = 2506 // Werte beibehalten
	FallbackValues Code = 2507 // Rückfallwerte übernehmen
)

// ChargeStatus maps the charging status
func ChargeStatus(c Code) (api.ChargeStatus, error) {
	switch c {
	case NotConnected:
		return api.StatusA, nil
	case SleepMode, ChargeTargetReached, StationLocked:
		return api.StatusB, nil
	case ActiveMode:
		return api.StatusC, nil
	default:
		return api.StatusNone, fmt.Errorf("invalid status: %d", c)
	}
}

// StatusReason reports waiting for authorization while access management (ChrgLok) requires a release (ChrgApv) not yet given
func StatusReason(chrgLok, chrgApv Code) api.Reason {
	if chrgLok == Yes && chrgApv != ChargingRelease {
		return api.ReasonWaitingForAuthorization
	}
	return api.ReasonUnknown
}
