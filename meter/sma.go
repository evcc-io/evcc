package meter

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"text/tabwriter"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/plugin/sma"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/speedwire/measurement"
)

// SMA supporting SMA Home Manager 2.0, SMA Energy Meter 30 and SMA inverter
type SMA struct {
	implement.Caps
	uri    string
	scale  float64
	usage  string
	dc     bool
	device *sma.Device
}

func init() {
	registry.AddCtx("sma", NewSMAFromConfig)
}

// NewSMAFromConfig creates an SMA meter from generic config
func NewSMAFromConfig(ctx context.Context, other map[string]any) (api.Meter, error) {
	cc := struct {
		batteryCapacity          `mapstructure:",squash"`
		batteryPowerLimits       `mapstructure:",squash"`
		batterySocLimits         `mapstructure:",squash"`
		pvMaxACPower             `mapstructure:",squash"`
		URI, Password, Interface string
		Usage                    string
		Serial                   uint32
		Scale                    float64 // scale power, swap energy registers
		DC                       bool    // expose DC measurements (pv/battery)
	}{
		Password: "0000",
		Scale:    1,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewSMA(ctx, cc.URI, cc.Password, cc.Interface, cc.Serial, cc.Scale, cc.Usage, cc.DC, cc.batteryCapacity.Decorator(), cc.batterySocLimits.Decorator(), cc.batteryPowerLimits, cc.pvMaxACPower.Decorator())
}

// NewSMA creates an SMA meter
func NewSMA(ctx context.Context, uri, password, iface string, serial uint32, scale float64, usage string, dc bool, capacity func() (float64, error), batterySocLimits func() (float64, float64, error), powerLimits batteryPowerLimits, maxACPower func() float64) (*SMA, error) {
	sm := &SMA{
		Caps:  implement.New(),
		uri:   uri,
		scale: scale,
		usage: usage,
		dc:    dc,
	}

	discoverer, err := sma.GetDiscoverer(iface)
	if err != nil {
		return nil, fmt.Errorf("discoverer: %w", err)
	}

	switch {
	case uri != "":
		sm.device, err = discoverer.DeviceByIP(uri, password)
		if err != nil {
			return nil, err
		}
	case serial > 0:
		sm.device = discoverer.DeviceBySerial(serial, password)
		if sm.device == nil {
			return nil, fmt.Errorf("device not found: %d", serial)
		}
	default:
		return nil, errors.New("missing uri or serial")
	}

	// call UpdateValues first to check if we get an error
	// ratings don't change, they are only read once
	values := sm.values()
	if err := sm.device.UpdateValues(append(values, measurement.ActivePowerMax, measurement.BatteryCapacity)...); err != nil {
		return nil, err
	}

	// start update loop manually to get values as fast as possible
	sm.device.Run(ctx, values...)

	isInverter := !sm.device.IsEnergyMeter()
	isHybridInverter := isInverter && dc

	if isInverter && usage == "battery" {
		implement.Has(sm, implement.Battery(sm.soc))
		if capacity == nil {
			capacity = sm.deviceCapacity()
		}
		implement.May(sm, implement.BatteryCapacity(capacity))
		implement.May(sm, implement.BatterySocLimiter(batterySocLimits))
		// the battery converter ratings require installer login
		implement.May(sm, implement.BatteryPowerLimiter(powerLimits.withDefault(sm.maxACPower()).Decorator()))
	}

	if isInverter && usage == "pv" {
		if maxACPower == nil {
			maxACPower = sm.maxACPower
		}
		implement.Has(sm, implement.MaxACPowerGetter(maxACPower))
	}

	if isInverter && usage == "grid" {
		implement.Has(sm, implement.PhaseCurrents(sm.gridCurrents))
		implement.Has(sm, implement.PhasePowers(sm.gridPowers))
	} else if !isHybridInverter {
		implement.Has(sm, implement.PhaseCurrents(sm.currents))
		implement.Has(sm, implement.PhasePowers(sm.powers))
	}

	if !(isHybridInverter && usage == "pv") {
		implement.Has(sm, implement.MeterReturnEnergy(sm.returnEnergy))
	}

	return sm, nil
}

// values returns the inverter values required by the usage
func (sm *SMA) values() []measurement.Value {
	res := []measurement.Value{measurement.VoltageL1, measurement.VoltageL2, measurement.VoltageL3}

	if sm.usage == "grid" {
		res = append(res, measurement.GridPowerImport, measurement.GridPowerExport, measurement.GridEnergyImportKWh, measurement.GridEnergyExportKWh)
		for _, phase := range gridPhases {
			res = append(res, "Metering.GridMs.A.phs"+phase, "Metering.GridMs.W.phs"+phase, "Metering.GridMs.WIn.phs"+phase)
		}
		return res
	}

	if sm.usage == "battery" {
		// health is not used by evcc itself
		res = append(res, measurement.BatteryCharge, measurement.BatteryHealth)
	}

	switch {
	case sm.dc && sm.usage == "pv":
		return append(res, measurement.PvPower, measurement.PvGenPower, measurement.DcPower, measurement.PvEnergyTotalKWh, measurement.PvGenEnergyKWh)
	case sm.dc && sm.usage == "battery":
		return append(res, measurement.BatteryDischargePower, measurement.BatteryChargePower, measurement.BatteryVoltage, measurement.BatteryCurrent,
			measurement.BatteryEnergyDischargeKWh, measurement.BatteryEnergyChargeKWh)
	}

	res = append(res, measurement.ActivePowerPlus, measurement.ActivePowerPlusL1, measurement.ActivePowerPlusL2, measurement.ActivePowerPlusL3,
		measurement.CurrentL1, measurement.CurrentL2, measurement.CurrentL3, measurement.ActiveEnergyPlusKWh)

	// charged energy, pv inverters don't provide it
	if sm.usage != "pv" || sm.scale < 0 {
		res = append(res, measurement.ActiveEnergyMinusKWh)
	}

	return res
}

// CurrentPower implements the api.Meter interface
func (sm *SMA) CurrentPower() (float64, error) {
	values, err := sm.device.Values()

	if !sm.device.IsEnergyMeter() {
		switch sm.usage {
		case "grid":
			// grid: import minus export (consumption positive)
			return values[measurement.GridPowerImport] - values[measurement.GridPowerExport], err
		case "pv":
			if sm.dc {
				for _, id := range []measurement.Value{measurement.PvPower, measurement.PvGenPower} {
					if p, ok := values[id]; ok {
						return p, err
					}
				}
				// some hybrids (e.g. STP SE) don't provide PvPower, only per-string DC power
				return values[measurement.DcPower], err
			}
		case "battery":
			if sm.dc {
				discharge, okDischarge := values[measurement.BatteryDischargePower]
				charge, okCharge := values[measurement.BatteryChargePower]
				if okDischarge && okCharge {
					return discharge - charge, err
				}
				return values[measurement.BatteryVoltage] * values[measurement.BatteryCurrent], err
			}
		}
	}

	return sm.scale * (values[measurement.ActivePowerPlus] - values[measurement.ActivePowerMinus]), err
}

var _ api.MeterEnergy = (*SMA)(nil)

// TotalEnergy implements the api.MeterEnergy interface
func (sm *SMA) TotalEnergy() (float64, error) {
	values, err := sm.device.Values()
	if err != nil {
		return 0, err
	}

	if !sm.device.IsEnergyMeter() {
		switch sm.usage {
		case "grid":
			return sma.AsEnergy(values, measurement.GridEnergyImportKWh)
		case "pv":
			if sm.dc {
				if _, ok := values[measurement.PvEnergyTotalKWh]; !ok {
					return sma.AsEnergy(values, measurement.PvGenEnergyKWh)
				}
				return sma.AsEnergy(values, measurement.PvEnergyTotalKWh)
			}
		case "battery":
			if sm.dc {
				return sma.AsEnergy(values, measurement.BatteryEnergyDischargeKWh)
			}
		}
	}

	id := measurement.ActiveEnergyPlusKWh
	if sm.scale < 0 {
		id = measurement.ActiveEnergyMinusKWh
	}

	return sma.AsEnergy(values, id)
}

// returnEnergy implements the api.MeterReturnEnergy interface
func (sm *SMA) returnEnergy() (float64, error) {
	values, err := sm.device.Values()
	if err != nil {
		return 0, err
	}

	if !sm.device.IsEnergyMeter() {
		switch sm.usage {
		case "grid":
			return sma.AsEnergy(values, measurement.GridEnergyExportKWh)
		case "battery":
			if sm.dc {
				return sma.AsEnergy(values, measurement.BatteryEnergyChargeKWh)
			}
		}
	}

	id := measurement.ActiveEnergyMinusKWh
	if sm.scale < 0 {
		id = measurement.ActiveEnergyPlusKWh
	}

	return sma.AsEnergy(values, id)
}

var _ api.PhaseVoltages = (*SMA)(nil)

// Voltages implements the api.PhaseVoltages interface
func (sm *SMA) Voltages() (float64, float64, float64, error) {
	values, err := sm.device.Values()

	var res [3]float64
	for i, id := range []measurement.Value{measurement.VoltageL1, measurement.VoltageL2, measurement.VoltageL3} {
		res[i] = values[id]
	}

	return res[0], res[1], res[2], err
}

// currents implements the api.PhaseCurrents interface
func (sm *SMA) currents() (float64, float64, float64, error) {
	values, err := sm.device.Values()

	var powers [3]float64
	for i, id := range []measurement.Value{measurement.ActivePowerMinusL1, measurement.ActivePowerMinusL2, measurement.ActivePowerMinusL3} {
		if p := values[id]; p > 0 {
			powers[i] = -p
		}
	}

	var res [3]float64
	for i, id := range []measurement.Value{measurement.CurrentL1, measurement.CurrentL2, measurement.CurrentL3} {
		res[i] = util.SignFromPower(values[id], powers[i])
	}

	return sm.scale * res[0], sm.scale * res[1], sm.scale * res[2], err
}

// powers implements the api.PhasePowers interface
func (sm *SMA) powers() (float64, float64, float64, error) {
	values, err := sm.device.Values()

	var res [3]float64
	for i, id := range []measurement.Value{measurement.ActivePowerPlusL1, measurement.ActivePowerPlusL2, measurement.ActivePowerPlusL3} {
		res[i] = values[id]
	}
	for i, id := range []measurement.Value{measurement.ActivePowerMinusL1, measurement.ActivePowerMinusL2, measurement.ActivePowerMinusL3} {
		res[i] -= values[id]
	}

	return sm.scale * res[0], sm.scale * res[1], sm.scale * res[2], err
}

// gridCurrents implements the api.PhaseCurrents interface for the grid meter of an inverter
func (sm *SMA) gridCurrents() (float64, float64, float64, error) {
	values, err := sm.device.Values()
	if err != nil {
		return 0, 0, 0, err
	}

	p1, p2, p3, err := gridPowers(values)
	if err != nil {
		return 0, 0, 0, err
	}

	var res [3]float64
	for i, p := range []float64{p1, p2, p3} {
		current, ok := values["Metering.GridMs.A.phs"+gridPhases[i]]
		if !ok {
			return 0, 0, 0, api.ErrNotAvailable
		}
		// unsigned
		res[i] = util.SignFromPower(current, p)
	}

	return res[0], res[1], res[2], nil
}

// gridPowers implements the api.PhasePowers interface for the grid meter of an inverter
func (sm *SMA) gridPowers() (float64, float64, float64, error) {
	values, err := sm.device.Values()
	if err != nil {
		return 0, 0, 0, err
	}

	return gridPowers(values)
}

// gridPhases are the suffixes of the SMA channel names
var gridPhases = [3]measurement.Value{"A", "B", "C"}

// gridPowers returns import minus export, not all inverters provide it per phase
func gridPowers(values map[measurement.Value]float64) (float64, float64, float64, error) {
	var res [3]float64
	for i, phase := range gridPhases {
		imp, okImp := values["Metering.GridMs.WIn.phs"+phase]
		exp, okExp := values["Metering.GridMs.W.phs"+phase]
		if !okImp || !okExp {
			return 0, 0, 0, api.ErrNotAvailable
		}
		res[i] = imp - exp
	}

	return res[0], res[1], res[2], nil
}

// maxACPower returns the inverter's nominal max active power (LRI 0x411E)
func (sm *SMA) maxACPower() float64 {
	values, err := sm.device.Values()
	if _, ok := values[measurement.ActivePowerMax]; err == nil && !ok {
		values, err = sm.device.ValuesFor(measurement.ActivePowerMax)
	}
	if err != nil {
		return 0
	}

	return values[measurement.ActivePowerMax]
}

// deviceCapacity returns the rated battery capacity reported by the device, nil if not available
func (sm *SMA) deviceCapacity() func() (float64, error) {
	values, err := sm.device.Values()
	if err != nil {
		return nil
	}

	if _, ok := values[measurement.BatteryCapacity]; !ok {
		return nil
	}

	return func() (float64, error) {
		values, err := sm.device.Values()
		if err != nil {
			return 0, err
		}

		wh, err := sma.AsEnergy(values, measurement.BatteryCapacity)
		return wh / 1e3, err
	}
}

// soc implements the api.Battery interface
func (sm *SMA) soc() (float64, error) {
	values, err := sm.device.Values()
	if err != nil {
		return 0, err
	}

	soc, ok := values[measurement.BatteryCharge]
	if !ok {
		return 0, api.ErrNotAvailable
	}

	return soc, nil
}

var _ api.Diagnosis = (*SMA)(nil)

// Diagnose implements the api.Diagnosis interface
func (sm *SMA) Diagnose() {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 1, ' ', 0)

	fmt.Fprintf(w, "  IP:\t%s\n", sm.device.Address())
	fmt.Fprintf(w, "  Serial:\t%d\n", sm.device.SerialNumber())
	fmt.Fprintf(w, "  EnergyMeter:\t%v\n", sm.device.IsEnergyMeter())
	fmt.Fprintln(w)

	if values, err := sm.device.AllValues(); err == nil {
		for _, id := range slices.Sorted(maps.Keys(values)) {
			fmt.Fprintf(w, "  %s:\t%s %s\n", id, strconv.FormatFloat(values[id], 'f', -1, 64), id.Unit())
		}
	}

	w.Flush()
}
