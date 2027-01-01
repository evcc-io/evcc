package sma

import (
	"fmt"
	"slices"
	"strings"

	"github.com/evcc-io/speedwire"
	"github.com/evcc-io/speedwire/proto"
)

// Value names a measurement. The names are part of the plugin configuration (value: ...).
type Value string

const (
	ActivePowerMax            Value = "ActivePowerMax"
	ActivePowerPlus           Value = "ActivePowerPlus"
	ActivePowerPlusL1         Value = "ActivePowerPlusL1"
	ActivePowerPlusL2         Value = "ActivePowerPlusL2"
	ActivePowerPlusL3         Value = "ActivePowerPlusL3"
	ActivePowerMinus          Value = "ActivePowerMinus"
	ActivePowerMinusL1        Value = "ActivePowerMinusL1"
	ActivePowerMinusL2        Value = "ActivePowerMinusL2"
	ActivePowerMinusL3        Value = "ActivePowerMinusL3"
	ActiveEnergyPlus          Value = "ActiveEnergyPlus"
	ActiveEnergyMinus         Value = "ActiveEnergyMinus"
	CurrentL1                 Value = "CurrentL1"
	CurrentL2                 Value = "CurrentL2"
	CurrentL3                 Value = "CurrentL3"
	VoltageL1                 Value = "VoltageL1"
	VoltageL2                 Value = "VoltageL2"
	VoltageL3                 Value = "VoltageL3"
	PvPower                   Value = "PvPower"
	PvGenPower                Value = "PvGenPower"
	DcPower                   Value = "DcPower"
	PvEnergyTotalKWh          Value = "PvEnergyTotalKWh"
	PvGenEnergyKWh            Value = "PvGenEnergyKWh"
	GridPowerImport           Value = "GridPowerImport"
	GridPowerExport           Value = "GridPowerExport"
	GridEnergyImportKWh       Value = "GridEnergyImportKWh"
	GridEnergyExportKWh       Value = "GridEnergyExportKWh"
	BatteryCharge             Value = "BatteryCharge"
	BatteryChargePower        Value = "BatteryChargePower"
	BatteryDischargePower     Value = "BatteryDischargePower"
	BatteryVoltage            Value = "BatteryVoltage"
	BatteryCurrent            Value = "BatteryCurrent"
	BatteryCapacity           Value = "BatteryCapacity"
	BatteryEnergyChargeKWh    Value = "BatteryEnergyChargeKWh"
	BatteryEnergyDischargeKWh Value = "BatteryEnergyDischargeKWh"
)

// maxStrings is the number of DC strings with individual values
const maxStrings = 6

// request is an LRI range read with a single request
type request struct {
	object      uint16
	first, last uint16
}

var requests = []request{
	{0x5100, 0x263F, 0x263F},
	{0x5100, 0x295A, 0x295A},
	{0x5100, 0x411E, 0x4120},
	{0x5100, 0x4166, 0x4166},
	{0x5100, 0x4635, 0x4639},
	{0x5100, 0x4640, 0x4642},
	{0x5100, 0x4648, 0x4655},
	{0x5100, 0x4657, 0x4657},
	{0x5100, 0x46AA, 0x46AE},
	{0x5100, 0x46C2, 0x46C2},
	{0x5100, 0x491E, 0x495D},
	{0x5100, 0x4969, 0x496A},
	{0x5180, 0x2148, 0x2148},
	{0x5180, 0x4164, 0x4164},
	{0x5200, 0x2377, 0x2377},
	{0x5380, 0x251E, 0x251E},
	{0x5380, 0x451E, 0x451E},
	{0x5380, 0x451F, 0x4521},
	{0x5400, 0x2601, 0x2622},
	{0x5400, 0x4623, 0x463B},
	{0x5400, 0x462E, 0x462F},
	{0x5400, 0x46C3, 0x46C3},
	{0x5400, 0x4967, 0x4988},
	{0x5800, 0x821E, 0x8220},
	{0x5800, 0x8234, 0x8234},
	{0x5800, 0x832A, 0x832A},
	{0x5800, 0x8937, 0x8937},
}

// inverterValue maps an LRI to a value
type inverterValue struct {
	value  Value
	object uint16
	lri    uint16
	class  uint8 // 0 matches any, the class differs between devices except for DC strings
	factor float64
	unit   string
}

// noStatus is the SMA code for status information not available, e.g. at night
const noStatus = 0xFFFFFD

// wattSeconds converts Wh counters, which are exposed in Ws like those of energy meters
const wattSeconds = 3600

// inverterValues is ordered by priority: later entries of the same value are alternatives
var inverterValues = []inverterValue{
	{ActivePowerPlus, 0x5100, 0x263F, 0, 1, "W"},
	{ActivePowerPlusL1, 0x5100, 0x4640, 0, 1, "W"},
	{ActivePowerPlusL2, 0x5100, 0x4641, 0, 1, "W"},
	{ActivePowerPlusL3, 0x5100, 0x4642, 0, 1, "W"},
	{ActivePowerMax, 0x5100, 0x411E, 0, 1, "W"},
	{"ActivePowerMaxWarning", 0x5100, 0x411F, 0, 1, "W"},
	{"ActivePowerMaxFault", 0x5100, 0x4120, 0, 1, "W"},
	{"ActivePowerLimit", 0x5800, 0x832A, 0, 1, "W"},

	{VoltageL1, 0x5100, 0x4648, 0, 0.01, "V"},
	{VoltageL2, 0x5100, 0x4649, 0, 0.01, "V"},
	{VoltageL3, 0x5100, 0x464A, 0, 0.01, "V"},
	{"VoltageL1L2", 0x5100, 0x464B, 0, 0.01, "V"},
	{"VoltageL2L3", 0x5100, 0x464C, 0, 0.01, "V"},
	{"VoltageL3L1", 0x5100, 0x464D, 0, 0.01, "V"},
	{CurrentL1, 0x5100, 0x4653, 0, 0.001, "A"},
	{CurrentL2, 0x5100, 0x4654, 0, 0.001, "A"},
	{CurrentL3, 0x5100, 0x4655, 0, 0.001, "A"},
	{CurrentL1, 0x5100, 0x4650, 0, 0.001, "A"},
	{CurrentL2, 0x5100, 0x4651, 0, 0.001, "A"},
	{CurrentL3, 0x5100, 0x4652, 0, 0.001, "A"},
	{"UtilityFrequency", 0x5100, 0x4657, 0, 0.01, "Hz"},

	{PvPower, 0x5100, 0x4635, 0, 1, "W"},
	{PvGenPower, 0x5100, 0x46C2, 0, 1, "W"},
	{GridPowerExport, 0x5100, 0x4636, 0, 1, "W"},
	{GridPowerImport, 0x5100, 0x4637, 0, 1, "W"},
	{"ConsumptionPower", 0x5100, 0x4639, 0, 1, "W"},
	{"SelfConsumptionPower", 0x5100, 0x46AB, 0, 1, "W"},

	{BatteryCharge, 0x5100, 0x295A, 0, 1, "%"},
	{BatteryChargePower, 0x5100, 0x4969, 0, 1, "W"},
	{BatteryDischargePower, 0x5100, 0x496A, 0, 1, "W"},
	{"BatteryTemperature", 0x5100, 0x495B, 0, 0.1, "°C"},
	{BatteryVoltage, 0x5100, 0x495C, 0, 0.01, "V"},
	{BatteryCurrent, 0x5100, 0x495D, 0, 0.001, "A"},
	{"BatteryChargeCycles", 0x5100, 0x491E, 0, 1, ""},
	{"BatteryChargeAh", 0x5100, 0x4926, 0, 1, "Ah"},
	{"BatteryDischargeAh", 0x5100, 0x4927, 0, 1, "Ah"},
	{BatteryCapacity, 0x5800, 0x8937, 0, 1, "Wh"},

	{ActiveEnergyPlus, 0x5400, 0x2601, 0, wattSeconds, "Ws"},
	{"ActiveEnergyPlusToday", 0x5400, 0x2622, 0, wattSeconds, "Ws"},
	{ActiveEnergyMinus, 0x5400, 0x4967, 0, wattSeconds, "Ws"},
	{"PvEnergyTotal", 0x5400, 0x4623, 0, wattSeconds, "Ws"},
	{"PvGenEnergy", 0x5400, 0x46C3, 0, wattSeconds, "Ws"},
	{"GridEnergyExport", 0x5400, 0x4624, 0, wattSeconds, "Ws"},
	{"GridEnergyImport", 0x5400, 0x4625, 0, wattSeconds, "Ws"},
	{"GridEnergyExportDay", 0x5400, 0x4627, 0, wattSeconds, "Ws"},
	{"GridEnergyImportDay", 0x5400, 0x4628, 0, wattSeconds, "Ws"},
	{"ConsumptionEnergy", 0x5400, 0x4626, 0, wattSeconds, "Ws"},
	{"SelfConsumption", 0x5100, 0x46AA, 0, wattSeconds, "Ws"},
	{"BatteryEnergyCharge", 0x5400, 0x463A, 0, wattSeconds, "Ws"},
	{"BatteryEnergyDischarge", 0x5400, 0x463B, 0, wattSeconds, "Ws"},

	{"TimeOperating", 0x5400, 0x462E, 0, 1, "s"},
	{"TimeFeed", 0x5400, 0x462F, 0, 1, "s"},
	{"TimeGridFailure", 0x5400, 0x4631, 0, 1, "s"},
	{"WaitTimeFeedIn", 0x5100, 0x4166, 0, 1, "s"},

	{"DeviceStatus", 0x5180, 0x2148, 0, 1, ""},
	{"DeviceGridRelay", 0x5180, 0x4164, 0, 1, ""},
	{"DeviceTemperature", 0x5200, 0x2377, 0, 0.01, "°C"},
	{"DeviceName", 0x5800, 0x821E, 0, 1, ""},
	{"DeviceClass", 0x5800, 0x821F, 0, 1, ""},
	{"DeviceType", 0x5800, 0x8220, 0, 1, ""},
	{"SoftwareVersion", 0x5800, 0x8234, 0, 1, ""},
}

// dcPowerLRI are the power per DC string and its alternative
var dcPowerLRI = []uint16{0x251E, 0x451E}

// meterValue maps an OBIS code to a value
type meterValue struct {
	value  Value
	factor float64
}

var (
	meterValues = map[proto.OBIS]meterValue{
		obis(13, 4):            {"PowerFactor", 0.001},
		obis(14, 4):            {"UtilityFrequency", 0.001},
		proto.OBIS(0x90000000): {"SoftwareVersion", 1},
	}

	units = map[Value]string{
		DcPower: "W",
	}
)

func obis(index, typ uint32) proto.OBIS {
	return proto.OBIS(index<<16 | typ<<8)
}

func init() {
	for i := range uint8(maxStrings) {
		for _, lri := range dcPowerLRI {
			inverterValues = append(inverterValues, inverterValue{Value(fmt.Sprintf("PowerS%d", i+1)), 0x5380, lri, i + 1, 1, "W"})
		}
		inverterValues = append(inverterValues,
			inverterValue{Value(fmt.Sprintf("VoltageS%d", i+1)), 0x5380, 0x451F, i + 1, 0.01, "V"},
			inverterValue{Value(fmt.Sprintf("CurrentS%d", i+1)), 0x5380, 0x4521, i + 1, 0.001, "A"},
		)
	}

	for _, v := range inverterValues {
		units[v.value] = v.unit
		if v.unit == "Ws" {
			units[v.value+"KWh"] = "kWh"
		}
	}

	// total and phases, index offset 20 per phase
	for phase, suffix := range []Value{"", "L1", "L2", "L3"} {
		for _, q := range []struct {
			index                 uint32
			name                  Value
			powerUnit, energyUnit string
		}{
			{1, "Active%sPlus", "W", "Ws"},
			{2, "Active%sMinus", "W", "Ws"},
			{3, "Reactive%sPlus", "var", "vars"},
			{4, "Reactive%sMinus", "var", "vars"},
			{9, "Apparent%sPlus", "VA", "VAs"},
			{10, "Apparent%sMinus", "VA", "VAs"},
		} {
			index := q.index + 20*uint32(phase)

			power := Value(fmt.Sprintf(string(q.name), "Power")) + suffix
			meterValues[obis(index, 4)] = meterValue{power, 0.1}
			units[power] = q.powerUnit

			energy := Value(fmt.Sprintf(string(q.name), "Energy")) + suffix
			meterValues[obis(index, 8)] = meterValue{energy, 1}
			units[energy] = q.energyUnit
		}

		if phase > 0 {
			index := 20 * uint32(phase)
			meterValues[obis(index+11, 4)] = meterValue{"Current" + suffix, 0.001}
			meterValues[obis(index+12, 4)] = meterValue{"Voltage" + suffix, 0.001}
			meterValues[obis(index+13, 4)] = meterValue{"PowerFactor" + suffix, 0.001}
		}
	}

	for _, v := range meterValues {
		if _, ok := units[v.value]; !ok {
			units[v.value] = ""
		}
	}
}

// ParseValue returns the value with the given name, ignoring case
func ParseValue(name string) (Value, error) {
	for v := range units {
		if strings.EqualFold(string(v), name) {
			return v, nil
		}
	}

	return "", fmt.Errorf("invalid value: %s", name)
}

// Unit returns the unit of the value
func (v Value) Unit() string {
	return units[v]
}

// IsEnergy returns true for energy counters and capacities
func (v Value) IsEnergy() bool {
	return slices.Contains([]string{"Ws", "Wh", "kWh", "vars", "VAs"}, v.Unit())
}

// lriKey identifies the records of a datapoint
type lriKey struct {
	object, lri uint16
}

// decodeRecord returns the numeric or text value, false if the device has no valid reading
func decodeRecord(r proto.Record, factor float64) (any, bool) {
	switch r.Kind {
	case proto.KindU32, proto.KindS32, proto.KindU64:
		return float64(r.Value) * factor, r.Valid
	case proto.KindString:
		return r.Text, true
	case proto.KindTags:
		for _, t := range r.Tags {
			if t.Active {
				return float64(t.ID), true
			}
		}
		// report explicitly, otherwise the previous status would be kept
		return float64(noStatus), true
	}

	return nil, false
}

// convertRecords converts inverter records to values, omitting those without valid reading
func convertRecords(records map[lriKey][]proto.Record) map[Value]any {
	res := make(map[Value]any)

	for _, def := range inverterValues {
		if _, ok := res[def.value]; ok {
			continue
		}

		for _, r := range records[lriKey{def.object, def.lri}] {
			if def.class != 0 && def.class != r.Class {
				continue
			}

			v, ok := decodeRecord(r, def.factor)
			if !ok {
				continue
			}

			res[def.value] = v
			if def.unit == "Ws" {
				res[def.value+"KWh"] = float64(r.Value) / 1e3
			}
		}
	}

	// sum of all strings, including those without individual value
	for _, lri := range dcPowerLRI {
		var sum float64
		var found bool

		for _, r := range records[lriKey{0x5380, lri}] {
			if r.Class > 0 && r.Valid {
				sum += float64(r.Value)
				found = true
			}
		}

		if found {
			res[DcPower] = sum
			break
		}
	}

	return res
}

// convertTelegram converts an energy meter telegram to values
func convertTelegram(t speedwire.Telegram) map[Value]any {
	res := make(map[Value]any, len(t.Values))

	for o, v := range t.Values {
		if def, ok := meterValues[o]; ok {
			res[def.value] = float64(v) * def.factor
		}
	}

	return res
}
